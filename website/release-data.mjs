const repository = "gehariharan/wasync";
const github = `https://github.com/${repository}`;
const versionPattern = /^v([0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9][A-Za-z0-9.-]*)?)$/;

const assets = {
  "mac-arm64": { suffix: "darwin_arm64.dmg", required: true },
  "mac-amd64": { suffix: "darwin_amd64.dmg", required: true },
  "windows-amd64": { suffix: "windows_amd64-setup.exe", required: true },
  "linux-amd64": { suffix: "linux_amd64.tar.gz", required: true },
  "linux-arm64": { suffix: "linux_arm64.tar.gz", required: true },
  "windows-amd64-zip": { suffix: "windows_amd64.zip" },
  "mac-arm64-pkg": { suffix: "darwin_arm64.pkg" },
  "mac-amd64-pkg": { suffix: "darwin_amd64.pkg" },
};
export const downloadKeys = Object.keys(assets);
const required = Object.values(assets).filter(asset => asset.required);

function parseVersion(tag) {
  const match = versionPattern.exec(tag || "");
  if (!match) return null;
  const version = match[1];
  const dash = version.indexOf("-");
  const coreText = dash === -1 ? version : version.slice(0, dash);
  const coreParts = coreText.split(".");
  if (coreParts.some(part => part.length > 1 && part.startsWith("0"))) return null;
  const core = coreParts.map(Number);
  const pre = dash === -1 ? [] : version.slice(dash + 1).split(".");
  if (pre.some(id => id === "")) return null;
  return { version, core, pre };
}

function compareIdent(a, b) {
  const numA = /^[0-9]+$/.test(a);
  const numB = /^[0-9]+$/.test(b);
  if (numA && numB) {
    const aa = BigInt(a);
    const bb = BigInt(b);
    return aa > bb ? 1 : aa < bb ? -1 : 0;
  }
  if (numA) return -1;
  if (numB) return 1;
  return a > b ? 1 : a < b ? -1 : 0;
}

function compareVersions(a, b) {
  for (let i = 0; i < 3; i++) {
    if (a.core[i] !== b.core[i]) return a.core[i] > b.core[i] ? 1 : -1;
  }
  if (a.pre.length === 0 && b.pre.length === 0) return 0;
  if (a.pre.length === 0) return 1;
  if (b.pre.length === 0) return -1;
  const len = Math.min(a.pre.length, b.pre.length);
  for (let i = 0; i < len; i++) {
    const compared = compareIdent(a.pre[i], b.pre[i]);
    if (compared !== 0) return compared;
  }
  return a.pre.length > b.pre.length ? 1 : a.pre.length < b.pre.length ? -1 : 0;
}

export function describeReleases(releases) {
  if (!Array.isArray(releases)) throw new TypeError("Expected a GitHub releases array");
  const candidates = [];
  for (const item of releases) {
    if (!item || item.draft) continue;
    const parsed = parseVersion(item.tag_name);
    if (!parsed) continue;
    const complete = required.every(asset =>
      item.assets?.some(entry => entry.name === `wasync_${parsed.version}_${asset.suffix}`)
    );
    if (complete) candidates.push({ item, parsed });
  }
  if (candidates.length === 0) return null;

  // Offer the highest final release; only use pre-releases when no final is complete.
  const finals = candidates.filter(candidate => !candidate.item.prerelease && candidate.parsed.pre.length === 0);
  const pool = finals.length > 0 ? finals : candidates;
  pool.sort((a, b) =>
    compareVersions(b.parsed, a.parsed) ||
    (b.item.published_at || "").localeCompare(a.item.published_at || "")
  );

  const { item: release, parsed: { version } } = pool[0];
  const downloads = {};
  for (const [key, assetSpec] of Object.entries(assets)) {
    const file = `wasync_${version}_${assetSpec.suffix}`;
    const asset = release.assets.find(entry => entry.name === file);
    if (asset) downloads[key] = {
      file,
      size: asset.size,
      url: asset.browser_download_url || `${github}/releases/download/v${version}/${file}`,
    };
  }
  const checksumAsset = release.assets.find(asset => asset.name === "checksums.txt");
  return {
    version,
    published_at: release.published_at,
    html_url: release.html_url || `${github}/releases/tag/v${version}`,
    checksums_url: checksumAsset?.browser_download_url || `${github}/releases/download/v${version}/checksums.txt`,
    downloads,
  };
}
