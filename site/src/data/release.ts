import fs from "node:fs";
import path from "node:path";

export interface ReleaseInfo {
  version: string;
  tag: string;
  isPrerelease: boolean;
  repoUrl: string;
  releasesUrl: string;
  releaseTagUrl: string;
  changelogUrl: string;
  licenseUrl: string;
  docsBaseUrl: string;
  assets: {
    macosArm64: { filename: string; url: string };
    windowsX64: { filename: string; url: string };
    androidApk: { filename: string; url: string };
    hubAmd64: { filename: string; url: string };
    hubArm64: { filename: string; url: string };
    hubDeploy: { filename: string; url: string };
    checksums: { filename: string; url: string };
  };
}

const REPO = "alfredxw/lever";
const REPO_URL = `https://github.com/${REPO}`;

function readLocalVersion(): string {
  try {
    const manifestPath = path.resolve(process.cwd(), "../desktop/package.json");
    const raw = fs.readFileSync(manifestPath, "utf-8");
    const parsed = JSON.parse(raw) as { version?: string };
    if (parsed.version && /^\d+\.\d+\.\d+/.test(parsed.version)) {
      return parsed.version;
    }
  } catch {
    // Fallback if built outside monorepo layout
  }
  return "0.5.0";
}

function resolveVersion(): { version: string; tag: string; isPrerelease: boolean } {
  const envTag = process.env.LEVER_RELEASE_TAG?.trim();
  const version = envTag ? envTag.replace(/^v/, "") : readLocalVersion();
  const tag = envTag && envTag.startsWith("v") ? envTag : `v${version}`;
  const isPrerelease =
    process.env.LEVER_RELEASE_PRERELEASE === "true" ||
    version.includes("-") ||
    version.startsWith("0.");
  return { version, tag, isPrerelease };
}

export function getReleaseInfo(): ReleaseInfo {
  const { version, tag, isPrerelease } = resolveVersion();
  const dlBase = `${REPO_URL}/releases/download/${tag}`;

  const macosFile = `lever-${version}-macos-arm64.dmg`;
  const windowsFile = `lever-${version}-windows-amd64-setup.exe`;
  const androidFile = `lever-mobile-${version}-android.apk`;
  const hubAmd64File = `lever-hub-${version}-linux-amd64.tar.gz`;
  const hubArm64File = `lever-hub-${version}-linux-arm64.tar.gz`;
  const hubDeployFile = `lever-hub-deploy-${version}.tar.gz`;

  return {
    version,
    tag,
    isPrerelease,
    repoUrl: REPO_URL,
    releasesUrl: `${REPO_URL}/releases`,
    releaseTagUrl: `${REPO_URL}/releases/tag/${tag}`,
    changelogUrl: `${REPO_URL}/blob/main/CHANGELOG.md`,
    licenseUrl: `${REPO_URL}/blob/main/LICENCE`,
    docsBaseUrl: `${REPO_URL}/blob/main`,
    assets: {
      macosArm64: { filename: macosFile, url: `${dlBase}/${macosFile}` },
      windowsX64: { filename: windowsFile, url: `${dlBase}/${windowsFile}` },
      androidApk: { filename: androidFile, url: `${dlBase}/${androidFile}` },
      hubAmd64: { filename: hubAmd64File, url: `${dlBase}/${hubAmd64File}` },
      hubArm64: { filename: hubArm64File, url: `${dlBase}/${hubArm64File}` },
      hubDeploy: { filename: hubDeployFile, url: `${dlBase}/${hubDeployFile}` },
      checksums: { filename: "SHA256SUMS", url: `${dlBase}/SHA256SUMS` },
    },
  };
}
