// 3-way block-level merge for Lever rich-text note documents, aligned with
// internal/notes/merge.go. Disjoint edits across paragraphs, list items,
// table cells, and node attributes combine without false conflicts.

export type NoteJSONNode = {
  type?: string;
  attrs?: Record<string, unknown>;
  marks?: { type: string; attrs?: Record<string, unknown> }[];
  text?: string;
  content?: NoteJSONNode[];
};

const CONFLICT = Symbol("note-merge-conflict");
const TEXT_BLOCKS = new Set(["paragraph", "heading", "codeBlock"]);

function canonical(value: unknown): string {
  if (value === undefined) return "undefined";
  if (value === null || typeof value !== "object") return JSON.stringify(value);
  if (Array.isArray(value)) {
    return "[" + value.map(canonical).join(",") + "]";
  }
  const obj = value as Record<string, unknown>;
  const keys = Object.keys(obj)
    .filter((k) => obj[k] !== undefined)
    .sort();
  return (
    "{" +
    keys.map((k) => JSON.stringify(k) + ":" + canonical(obj[k])).join(",") +
    "}"
  );
}

function nodeKeys(nodes: NoteJSONNode[]): string[] {
  return nodes.map((node) => canonical(node));
}

function arraysEqual(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

function lcs(a: string[], b: string[]): number[] {
  const n = a.length;
  const m = b.length;
  const table: number[][] = Array.from({ length: n + 1 }, () =>
    new Array<number>(m + 1).fill(0),
  );
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      if (a[i] === b[j]) {
        table[i][j] = table[i + 1][j + 1] + 1;
      } else {
        table[i][j] = Math.max(table[i + 1][j], table[i][j + 1]);
      }
    }
  }
  const match = new Array<number>(n).fill(-1);
  let i = 0;
  let j = 0;
  while (i < n) {
    if (j < m && a[i] === b[j]) {
      match[i] = j;
      i++;
      j++;
    } else if (j < m && table[i][j + 1] >= table[i + 1][j]) {
      j++;
    } else {
      match[i] = -1;
      i++;
    }
  }
  return match;
}

type EditHunk = {
  bFrom: number;
  bTo: number;
  sFrom: number;
  sTo: number;
};

function diffHunks(match: number[], baseLen: number, sideLen: number): EditHunk[] {
  const hunks: EditHunk[] = [];
  let bCur = 0;
  let sCur = 0;
  for (let bi = 0; bi <= baseLen; bi++) {
    if (bi < baseLen && match[bi] < 0) continue;
    const si = bi < baseLen ? match[bi] : sideLen;
    if (bCur !== bi || sCur !== si) {
      hunks.push({ bFrom: bCur, bTo: bi, sFrom: sCur, sTo: si });
    }
    bCur = bi + 1;
    sCur = si + 1;
  }
  return hunks;
}

function hunksOverlap(a: EditHunk, b: EditHunk): boolean {
  if (a.bFrom === a.bTo && b.bFrom === b.bTo) {
    return a.bFrom === b.bFrom;
  }
  if (a.bFrom === a.bTo) {
    return a.bFrom > b.bFrom && a.bFrom < b.bTo;
  }
  if (b.bFrom === b.bTo) {
    return b.bFrom > a.bFrom && b.bFrom < a.bTo;
  }
  return Math.max(a.bFrom, b.bFrom) < Math.min(a.bTo, b.bTo);
}

function hunkBefore(a: EditHunk, b: EditHunk): boolean {
  if (a.bFrom !== b.bFrom) return a.bFrom < b.bFrom;
  return a.bTo < b.bTo;
}

function containsSubslice(side: string[], base: string[]): number {
  for (let at = 0; at + base.length <= side.length; at++) {
    let ok = true;
    for (let i = 0; i < base.length; i++) {
      if (side[at + i] !== base[i]) {
        ok = false;
        break;
      }
    }
    if (ok) return at;
  }
  return -1;
}

function nodeTaskId(node: NoteJSONNode): string {
  const id = node.attrs?.taskId;
  return typeof id === "string" && id.length > 0 ? id : "";
}

function blockAnchor(node: NoteJSONNode): string {
  if (node.type === "paragraph") {
    const id = nodeTaskId(node);
    return id ? `p:${id}` : "";
  }
  if (
    node.type === "listItem" &&
    node.content &&
    node.content.length > 0 &&
    node.content[0].type === "paragraph"
  ) {
    const id = nodeTaskId(node.content[0]);
    return id ? `li:${id}` : "";
  }
  return "";
}

function anchorKeys(
  nodes: NoteJSONNode[],
  shared: Set<string>,
  prefix: string,
): string[] {
  return nodes.map((node, index) => {
    const id = blockAnchor(node);
    return id && shared.has(id) ? id : `${prefix}${index}`;
  });
}

function pickValue<T>(base: T, local: T, remote: T): T | typeof CONFLICT {
  const b = canonical(base);
  const l = canonical(local);
  const r = canonical(remote);
  if (l === b || l === r) return remote;
  if (r === b) return local;
  return CONFLICT;
}

function mergeAttrs(
  base: Record<string, unknown> | undefined,
  local: Record<string, unknown> | undefined,
  remote: Record<string, unknown> | undefined,
): Record<string, unknown> | undefined | typeof CONFLICT {
  const b = canonical(base ?? null);
  const l = canonical(local ?? null);
  const r = canonical(remote ?? null);
  if (l === b || l === r) return remote;
  if (r === b) return local;

  const bm = base ?? {};
  const lm = local ?? {};
  const rm = remote ?? {};
  const keys = new Set<string>([
    ...Object.keys(bm),
    ...Object.keys(lm),
    ...Object.keys(rm),
  ]);
  const out: Record<string, unknown> = {};
  for (const key of keys) {
    const bVal = bm[key];
    const lVal = lm[key];
    const rVal = rm[key];
    const bc = canonical(bVal);
    const lc = canonical(lVal);
    const rc = canonical(rVal);
    if (lc === bc || lc === rc) {
      if (rVal !== undefined) out[key] = rVal;
    } else if (rc === bc) {
      if (lVal !== undefined) out[key] = lVal;
    } else {
      return CONFLICT;
    }
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

function mergeNode(
  base: NoteJSONNode,
  local: NoteJSONNode,
  remote: NoteJSONNode,
): NoteJSONNode | typeof CONFLICT {
  if (base.type !== local.type || base.type !== remote.type) {
    return CONFLICT;
  }
  const attrs = mergeAttrs(base.attrs, local.attrs, remote.attrs);
  if (attrs === CONFLICT) return CONFLICT;

  const marks = pickValue(base.marks, local.marks, remote.marks);
  if (marks === CONFLICT) return CONFLICT;

  const text = pickValue(base.text, local.text, remote.text);
  if (text === CONFLICT) return CONFLICT;

  let content: NoteJSONNode[] | undefined | typeof CONFLICT;
  if (base.type && TEXT_BLOCKS.has(base.type)) {
    content = pickValue(base.content, local.content, remote.content);
  } else {
    content = mergeList(
      base.content ?? [],
      local.content ?? [],
      remote.content ?? [],
    );
    if (content !== CONFLICT && content.length === 0 && !base.content && !local.content && !remote.content) {
      content = undefined;
    }
  }
  if (content === CONFLICT) return CONFLICT;

  const out: NoteJSONNode = {};
  if (base.type !== undefined) out.type = base.type;
  if (attrs !== undefined) out.attrs = attrs;
  if (marks !== undefined) out.marks = marks;
  if (text !== undefined) out.text = text;
  if (content !== undefined) out.content = content;
  return out;
}

function mergeChunkByAnchors(
  base: NoteJSONNode[],
  local: NoteJSONNode[],
  remote: NoteJSONNode[],
  bk: string[],
  lk: string[],
  rk: string[],
): { matched: true; result: NoteJSONNode[] | typeof CONFLICT } | { matched: false } {
  if (
    base.length === 0 ||
    (base.length === 1 && local.length === 1 && remote.length === 1)
  ) {
    return { matched: false };
  }
  const count = (nodes: NoteJSONNode[]) => {
    const map = new Map<string, number>();
    for (const node of nodes) {
      const id = blockAnchor(node);
      if (id) map.set(id, (map.get(id) ?? 0) + 1);
    }
    return map;
  };
  const bc = count(base);
  const lc = count(local);
  const rc = count(remote);
  const shared = new Set<string>();
  for (const [id, n] of bc) {
    if (n === 1 && lc.get(id) === 1 && rc.get(id) === 1) {
      shared.add(id);
    }
  }
  if (shared.size === 0) return { matched: false };

  const ba = anchorKeys(base, shared, "\x00b:");
  const la = anchorKeys(local, shared, "\x00l:");
  const ra = anchorKeys(remote, shared, "\x00r:");
  const toLocal = lcs(ba, la);
  const toRemote = lcs(ba, ra);

  const out: NoteJSONNode[] = [];
  let b = 0;
  let l = 0;
  let r = 0;
  let matchedAny = false;
  for (;;) {
    let next = b;
    while (
      next < base.length &&
      (!shared.has(ba[next]) || toLocal[next] < l || toRemote[next] < r)
    ) {
      next++;
    }
    if (next === base.length) {
      if (!matchedAny) return { matched: false };
      const tail = mergeChunk(
        base.slice(b),
        local.slice(l),
        remote.slice(r),
        bk.slice(b),
        lk.slice(l),
        rk.slice(r),
      );
      if (tail === CONFLICT) return { matched: true, result: CONFLICT };
      out.push(...tail);
      return { matched: true, result: out };
    }
    matchedAny = true;
    const le = toLocal[next];
    const re = toRemote[next];
    const gap = mergeChunk(
      base.slice(b, next),
      local.slice(l, le),
      remote.slice(r, re),
      bk.slice(b, next),
      lk.slice(l, le),
      rk.slice(r, re),
    );
    if (gap === CONFLICT) return { matched: true, result: CONFLICT };
    out.push(...gap);
    const merged = mergeNode(base[next], local[le], remote[re]);
    if (merged === CONFLICT) return { matched: true, result: CONFLICT };
    out.push(merged);
    b = next + 1;
    l = le + 1;
    r = re + 1;
  }
}

function mergeChunk(
  base: NoteJSONNode[],
  local: NoteJSONNode[],
  remote: NoteJSONNode[],
  bk: string[],
  lk: string[],
  rk: string[],
): NoteJSONNode[] | typeof CONFLICT {
  if (arraysEqual(lk, bk) || arraysEqual(lk, rk)) return [...remote];
  if (arraysEqual(rk, bk)) return [...local];
  if (base.length === 0) return [...local, ...remote];

  const anchored = mergeChunkByAnchors(base, local, remote, bk, lk, rk);
  if (anchored.matched) return anchored.result;

  if (base.length === local.length && base.length === remote.length) {
    const out: NoteJSONNode[] = [];
    for (let i = 0; i < base.length; i++) {
      const merged = mergeNode(base[i], local[i], remote[i]);
      if (merged === CONFLICT) return CONFLICT;
      out.push(merged);
    }
    return out;
  }

  const atLocal = containsSubslice(lk, bk);
  if (atLocal >= 0) {
    return [
      ...local.slice(0, atLocal),
      ...remote,
      ...local.slice(atLocal + base.length),
    ];
  }
  const atRemote = containsSubslice(rk, bk);
  if (atRemote >= 0) {
    return [
      ...remote.slice(0, atRemote),
      ...local,
      ...remote.slice(atRemote + base.length),
    ];
  }
  return CONFLICT;
}

function mergeList(
  base: NoteJSONNode[],
  local: NoteJSONNode[],
  remote: NoteJSONNode[],
): NoteJSONNode[] | typeof CONFLICT {
  const bk = nodeKeys(base);
  const lk = nodeKeys(local);
  const rk = nodeKeys(remote);
  if (arraysEqual(lk, bk) || arraysEqual(lk, rk)) return [...remote];
  if (arraysEqual(rk, bk)) return [...local];

  const lHunks = diffHunks(lcs(bk, lk), base.length, local.length);
  const rHunks = diffHunks(lcs(bk, rk), base.length, remote.length);

  const out: NoteJSONNode[] = [];
  let bCur = 0;
  let lCur = 0;
  let rCur = 0;
  let li = 0;
  let ri = 0;

  const emitBase = (to: number) => {
    if (to > bCur) {
      const delta = to - bCur;
      out.push(...base.slice(bCur, to));
      bCur = to;
      lCur += delta;
      rCur += delta;
    }
  };

  while (li < lHunks.length || ri < rHunks.length) {
    if (ri >= rHunks.length) {
      const lh = lHunks[li++];
      emitBase(lh.bFrom);
      out.push(...local.slice(lh.sFrom, lh.sTo));
      bCur = lh.bTo;
      lCur = lh.sTo;
      rCur += lh.bTo - lh.bFrom;
    } else if (li >= lHunks.length) {
      const rh = rHunks[ri++];
      emitBase(rh.bFrom);
      out.push(...remote.slice(rh.sFrom, rh.sTo));
      bCur = rh.bTo;
      lCur += rh.bTo - rh.bFrom;
      rCur = rh.sTo;
    } else if (
      !hunksOverlap(lHunks[li], rHunks[ri]) &&
      hunkBefore(lHunks[li], rHunks[ri])
    ) {
      const lh = lHunks[li++];
      emitBase(lh.bFrom);
      out.push(...local.slice(lh.sFrom, lh.sTo));
      bCur = lh.bTo;
      lCur = lh.sTo;
      rCur += lh.bTo - lh.bFrom;
    } else if (!hunksOverlap(lHunks[li], rHunks[ri])) {
      const rh = rHunks[ri++];
      emitBase(rh.bFrom);
      out.push(...remote.slice(rh.sFrom, rh.sTo));
      bCur = rh.bTo;
      lCur += rh.bTo - rh.bFrom;
      rCur = rh.sTo;
    } else {
      const spanFrom = Math.min(lHunks[li].bFrom, rHunks[ri].bFrom);
      let spanTo = Math.max(lHunks[li].bTo, rHunks[ri].bTo);
      emitBase(spanFrom);
      const lStart = lCur;
      const rStart = rCur;
      let lastL = -1;
      let lastR = -1;
      for (;;) {
        let extended = false;
        while (
          li < lHunks.length &&
          hunksOverlap({ bFrom: spanFrom, bTo: spanTo, sFrom: 0, sTo: 0 }, lHunks[li])
        ) {
          if (lHunks[li].bTo > spanTo) {
            spanTo = lHunks[li].bTo;
            extended = true;
          }
          lastL = li++;
        }
        while (
          ri < rHunks.length &&
          hunksOverlap({ bFrom: spanFrom, bTo: spanTo, sFrom: 0, sTo: 0 }, rHunks[ri])
        ) {
          if (rHunks[ri].bTo > spanTo) {
            spanTo = rHunks[ri].bTo;
            extended = true;
          }
          lastR = ri++;
        }
        if (!extended) break;
      }
      const lEnd =
        lastL >= 0
          ? lHunks[lastL].sTo + (spanTo - lHunks[lastL].bTo)
          : lStart + (spanTo - spanFrom);
      const rEnd =
        lastR >= 0
          ? rHunks[lastR].sTo + (spanTo - rHunks[lastR].bTo)
          : rStart + (spanTo - spanFrom);
      const chunk = mergeChunk(
        base.slice(spanFrom, spanTo),
        local.slice(lStart, lEnd),
        remote.slice(rStart, rEnd),
        bk.slice(spanFrom, spanTo),
        lk.slice(lStart, lEnd),
        rk.slice(rStart, rEnd),
      );
      if (chunk === CONFLICT) return CONFLICT;
      out.push(...chunk);
      bCur = spanTo;
      lCur = lEnd;
      rCur = rEnd;
    }
  }
  emitBase(base.length);
  return out;
}

function hasDuplicateTaskIds(nodes: NoteJSONNode[]): boolean {
  const seen = new Set<string>();
  const walk = (list: NoteJSONNode[]): boolean => {
    for (const node of list) {
      const id = nodeTaskId(node);
      if (id) {
        if (seen.has(id)) return true;
        seen.add(id);
      }
      if (node.content && walk(node.content)) return true;
    }
    return false;
  };
  return walk(nodes);
}

/**
 * 3-way merges two block arrays from a common base. Returns null on overlapping conflict.
 */
export function mergeNoteBlocks(
  base: NoteJSONNode[],
  local: NoteJSONNode[],
  remote: NoteJSONNode[],
): NoteJSONNode[] | null {
  const merged = mergeList(base, local, remote);
  if (merged === CONFLICT) return null;
  if (hasDuplicateTaskIds(merged)) return null;
  return merged;
}

/**
 * 3-way merges two TipTap `doc` JSON objects from a common base. Returns null on conflict.
 */
export function mergeNoteJSON(
  base: NoteJSONNode,
  local: NoteJSONNode,
  remote: NoteJSONNode,
): NoteJSONNode | null {
  if (base.type !== "doc" || local.type !== "doc" || remote.type !== "doc") {
    return null;
  }
  const merged = mergeNoteBlocks(
    base.content ?? [],
    local.content ?? [],
    remote.content ?? [],
  );
  if (!merged) return null;
  return { type: "doc", content: merged };
}

/**
 * 3-way merges a single text field (e.g. title or project). Returns null on conflict.
 */
export function mergeNoteText(
  base: string,
  local: string,
  remote: string,
): string | null {
  if (local === base || local === remote) return remote;
  if (remote === base) return local;
  return null;
}
