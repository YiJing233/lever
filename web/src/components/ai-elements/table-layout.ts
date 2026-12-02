export interface HastLikeNode {
  type?: string;
  tagName?: string;
  value?: string;
  properties?: Record<string, unknown>;
  children?: HastLikeNode[];
}

export interface TableCellMetric {
  maxLineEm: number;
  longestTokenEm: number;
}

export interface TableColumnMetric {
  minWidthEm: number;
  prefWidthEm: number;
  weight: number;
}

export interface TableLayoutMetrics {
  columns: TableColumnMetric[];
  minWidthEm: number;
  prefWidthEm: number;
}

const MAX_SAMPLED_BODY_ROWS = 48;
const CELL_PADDING_EM = 1.8;
const MAX_TOKEN_FLOOR_EM = 10.5;
const MIN_COLUMN_EM = 4.0;
const MAX_MIN_COLUMN_EM = 18.0;
const MAX_PREF_COLUMN_EM = 28.0;

function roundHalfEm(value: number): number {
  return Math.ceil(value * 2) / 2;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

function isFullWidthCodePoint(cp: number): boolean {
  return (
    (cp >= 0x1100 && cp <= 0x115f) ||
    cp === 0x2329 ||
    cp === 0x232a ||
    (cp >= 0x2e80 && cp <= 0x303e) ||
    (cp >= 0x3040 && cp <= 0xa4cf) ||
    (cp >= 0xac00 && cp <= 0xd7a3) ||
    (cp >= 0xf900 && cp <= 0xfaff) ||
    (cp >= 0xfe10 && cp <= 0xfe19) ||
    (cp >= 0xfe30 && cp <= 0xfe6f) ||
    (cp >= 0xff01 && cp <= 0xff60) ||
    (cp >= 0xffe0 && cp <= 0xffe6) ||
    (cp >= 0x1f300 && cp <= 0x1faff) ||
    (cp >= 0x20000 && cp <= 0x3fffd)
  );
}

function charVisualWidth(cp: number, inCode: boolean): number {
  if (isFullWidthCodePoint(cp)) return 1.0;
  if (cp <= 0x7f) {
    if (inCode) return cp === 0x20 ? 0.45 : 0.62;
    const ch = String.fromCharCode(cp);
    if (" .,;:'\"!|ilItfjr()[]".includes(ch)) return 0.38;
    if ("WMmw@%&".includes(ch)) return 0.76;
    if (cp >= 0x41 && cp <= 0x5a) return 0.66;
    return 0.56;
  }
  return 0.7;
}

class CellMeasurer {
  maxLineEm = 0;
  longestTokenEm = 0;
  private currentLineEm = 0;
  private currentTokenEm = 0;
  private pendingSpace = false;

  addText(text: string, inCode = false) {
    for (const ch of text) {
      if (ch === "\n" || ch === "\r") {
        this.breakLine();
        continue;
      }
      if (/\s/.test(ch)) {
        this.flushToken();
        if (this.currentLineEm > 0) this.pendingSpace = true;
        continue;
      }
      if (this.pendingSpace) {
        this.currentLineEm += 0.38;
        this.pendingSpace = false;
      }
      const cp = ch.codePointAt(0) ?? 0;
      const width = charVisualWidth(cp, inCode);
      this.currentLineEm += width;
      if (isFullWidthCodePoint(cp)) {
        this.flushToken();
      } else {
        this.currentTokenEm += width;
      }
    }
  }

  addInlineBox(widthEm: number, unbreakable = true) {
    if (this.pendingSpace) {
      this.currentLineEm += 0.38;
      this.pendingSpace = false;
    }
    this.currentLineEm += widthEm;
    if (unbreakable) {
      this.longestTokenEm = Math.max(this.longestTokenEm, widthEm);
    }
  }

  addPadding(widthEm: number) {
    this.currentLineEm += widthEm;
    if (this.currentTokenEm > 0) {
      this.currentTokenEm += widthEm;
    }
  }

  flushToken() {
    if (this.currentTokenEm > this.longestTokenEm) {
      this.longestTokenEm = this.currentTokenEm;
    }
    this.currentTokenEm = 0;
  }

  breakLine() {
    this.flushToken();
    if (this.currentLineEm > this.maxLineEm) {
      this.maxLineEm = this.currentLineEm;
    }
    this.currentLineEm = 0;
    this.pendingSpace = false;
  }

  finish(): TableCellMetric {
    this.breakLine();
    return {
      maxLineEm: this.maxLineEm,
      longestTokenEm: this.longestTokenEm,
    };
  }
}

export function measurePlainCellText(text: string): TableCellMetric {
  const measurer = new CellMeasurer();
  measurer.addText(text, false);
  return measurer.finish();
}

function hasHiddenClass(properties?: Record<string, unknown>): boolean {
  const raw = properties?.className ?? properties?.class;
  const classes = Array.isArray(raw)
    ? raw.map(String)
    : typeof raw === "string"
      ? raw.split(/\s+/)
      : [];
  return classes.some((cls) => cls === "katex-mathml" || cls === "sr-only");
}

function numericSpan(
  properties: Record<string, unknown> | undefined,
  camel: string,
  lower: string,
): number {
  const value = properties?.[camel] ?? properties?.[lower];
  const parsed = typeof value === "number" ? value : Number(value);
  return Number.isFinite(parsed) && parsed > 1 ? parsed : 1;
}

const BLOCK_TAGS = new Set(["p", "div", "li", "ul", "ol", "pre", "blockquote"]);

function walkHastCell(
  node: HastLikeNode,
  measurer: CellMeasurer,
  inCode: boolean,
) {
  if (node.type === "text" && typeof node.value === "string") {
    measurer.addText(node.value, inCode);
    return;
  }
  if (node.type !== "element") return;
  const tag = node.tagName?.toLowerCase();
  if (!tag || hasHiddenClass(node.properties)) return;

  if (tag === "br") {
    measurer.breakLine();
    return;
  }
  if (tag === "img") {
    measurer.addInlineBox(6.0, true);
    return;
  }
  if (tag === "lever-citation") {
    measurer.addInlineBox(2.4, true);
    return;
  }

  const isBlock = BLOCK_TAGS.has(tag);
  if (isBlock) measurer.breakLine();

  const nextInCode = inCode || tag === "code" || tag === "kbd";
  if (tag === "code" && !inCode) {
    measurer.flushToken();
  }
  if (node.children) {
    for (const child of node.children) {
      walkHastCell(child, measurer, nextInCode);
    }
  }
  if (tag === "code" && !inCode) {
    // Account for Streamdown's inline-code horizontal padding (px-1.5).
    measurer.addPadding(0.6);
    measurer.flushToken();
  }

  if (isBlock) measurer.breakLine();
}

function measureHastCell(cell: HastLikeNode): TableCellMetric {
  const measurer = new CellMeasurer();
  if (cell.children) {
    for (const child of cell.children) {
      walkHastCell(child, measurer, false);
    }
  }
  return measurer.finish();
}

function extractTableRows(table: HastLikeNode): {
  headerRows: HastLikeNode[];
  bodyRows: HastLikeNode[];
} {
  const headerRows: HastLikeNode[] = [];
  const bodyRows: HastLikeNode[] = [];
  if (!table.children) return { headerRows, bodyRows };

  const pushRows = (parent: HastLikeNode, target: HastLikeNode[]) => {
    if (!parent.children) return;
    for (const child of parent.children) {
      if (child.type === "element" && child.tagName?.toLowerCase() === "tr") {
        target.push(child);
      }
    }
  };

  for (const child of table.children) {
    if (child.type !== "element") continue;
    const tag = child.tagName?.toLowerCase();
    if (tag === "thead") {
      pushRows(child, headerRows);
    } else if (tag === "tbody" || tag === "tfoot") {
      pushRows(child, bodyRows);
    } else if (tag === "tr") {
      const cells = (child.children ?? []).filter(
        (c) =>
          c.type === "element" &&
          (c.tagName?.toLowerCase() === "th" ||
            c.tagName?.toLowerCase() === "td"),
      );
      if (
        headerRows.length === 0 &&
        bodyRows.length === 0 &&
        cells.length > 0 &&
        cells.every((c) => c.tagName?.toLowerCase() === "th")
      ) {
        headerRows.push(child);
      } else {
        bodyRows.push(child);
      }
    }
  }

  return { headerRows, bodyRows };
}

export function computeTableLayout(
  headerRow: TableCellMetric[],
  bodyRows: TableCellMetric[][],
): TableLayoutMetrics | null {
  const columnCount = Math.max(
    headerRow.length,
    ...bodyRows.map((row) => row.length),
    0,
  );
  if (columnCount < 2) return null;

  let hasAnyContent = false;
  const rawColumns: { minWidthEm: number; prefWidthEm: number }[] = [];

  for (let col = 0; col < columnCount; col++) {
    const header = headerRow[col];
    const headerEm = header?.maxLineEm ?? 0;
    const headerTokenEm = header?.longestTokenEm ?? 0;
    let bodyMaxEm = 0;
    let bodyMaxTokenEm = 0;

    for (const row of bodyRows) {
      const cell = row[col];
      if (!cell) continue;
      if (cell.maxLineEm > bodyMaxEm) bodyMaxEm = cell.maxLineEm;
      if (cell.longestTokenEm > bodyMaxTokenEm) {
        bodyMaxTokenEm = cell.longestTokenEm;
      }
    }

    const peakEm = Math.max(headerEm, bodyMaxEm);
    if (peakEm > 0) hasAnyContent = true;

    const tokenFloorEm = Math.min(
      MAX_TOKEN_FLOOR_EM,
      Math.max(headerTokenEm, bodyMaxTokenEm),
    );

    let minContentEm: number;
    let prefWidthEm: number;

    if (peakEm <= 7) {
      minContentEm = Math.max(peakEm, tokenFloorEm);
      const minWidthEm = roundHalfEm(
        clamp(minContentEm + CELL_PADDING_EM, MIN_COLUMN_EM, 8.5),
      );
      rawColumns.push({ minWidthEm, prefWidthEm: minWidthEm });
      continue;
    }

    if (peakEm <= 20) {
      minContentEm = 6.5 + (peakEm - 7) * 0.28;
      if (headerEm <= 7.5) minContentEm = Math.max(minContentEm, headerEm);
      minContentEm = Math.max(minContentEm, tokenFloorEm);
      prefWidthEm = Math.min(peakEm + 2.0, 18.0);
    } else {
      minContentEm = 10.2 + Math.min(6.0, Math.log2(peakEm / 20) * 2.25);
      minContentEm = Math.max(minContentEm, tokenFloorEm);
      prefWidthEm = Math.min(
        MAX_PREF_COLUMN_EM,
        16.0 + Math.log2(peakEm / 20) * 4.0,
      );
    }

    const minWidthEm = roundHalfEm(
      clamp(minContentEm + CELL_PADDING_EM, MIN_COLUMN_EM, MAX_MIN_COLUMN_EM),
    );
    const quantizedPref = roundHalfEm(Math.max(prefWidthEm, minWidthEm));
    rawColumns.push({ minWidthEm, prefWidthEm: quantizedPref });
  }

  if (!hasAnyContent) return null;

  const totalMin = rawColumns.reduce((sum, col) => sum + col.minWidthEm, 0);
  const totalPref = rawColumns.reduce((sum, col) => sum + col.prefWidthEm, 0);

  let assignedWeight = 0;
  const columns: TableColumnMetric[] = rawColumns.map((col, index) => {
    if (index === rawColumns.length - 1) {
      return {
        ...col,
        weight: Math.max(0.1, Number((100 - assignedWeight).toFixed(2))),
      };
    }
    const weight = Number(((col.minWidthEm / totalMin) * 100).toFixed(2));
    assignedWeight += weight;
    return { ...col, weight };
  });

  return {
    columns,
    minWidthEm: roundHalfEm(totalMin),
    prefWidthEm: roundHalfEm(totalPref),
  };
}

export function analyzeHastTable(
  node: HastLikeNode | undefined,
): TableLayoutMetrics | null {
  if (!node || node.type !== "element") return null;
  const { headerRows, bodyRows } = extractTableRows(node);
  const sampledBody = bodyRows.slice(0, MAX_SAMPLED_BODY_ROWS);

  const rowCells = (row: HastLikeNode) =>
    (row.children ?? []).filter(
      (child) =>
        child.type === "element" &&
        (child.tagName?.toLowerCase() === "th" ||
          child.tagName?.toLowerCase() === "td"),
    );

  for (const row of [...headerRows, ...sampledBody]) {
    for (const cell of rowCells(row)) {
      if (
        numericSpan(cell.properties, "colSpan", "colspan") > 1 ||
        numericSpan(cell.properties, "rowSpan", "rowspan") > 1
      ) {
        return null;
      }
    }
  }

  const headerMetrics =
    headerRows.length > 0 ? rowCells(headerRows[0]).map(measureHastCell) : [];
  const bodyMetrics = sampledBody.map((row) =>
    rowCells(row).map(measureHastCell),
  );

  return computeTableLayout(headerMetrics, bodyMetrics);
}
