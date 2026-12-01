import assert from "node:assert/strict";
import { test } from "node:test";
import { describeReleases } from "../release-data.mjs";

const required = [
  "darwin_arm64.dmg",
  "darwin_amd64.dmg",
  "windows_amd64-setup.exe",
  "linux_amd64.tar.gz",
  "linux_arm64.tar.gz",
];

function release(version, { published, files = required, draft = false } = {}) {
  return {
    tag_name: `v${version}`,
    draft,
    prerelease: version.includes("-"),
    published_at: published,
    html_url: `https://github.com/gehariharan/wasync/releases/tag/v${version}`,
    assets: files.map((suffix, index) => ({
      name: `wasync_${version}_${suffix}`,
      size: index + 1,
      browser_download_url: `https://github.com/gehariharan/wasync/releases/download/v${version}/wasync_${version}_${suffix}`,
    })),
  };
}

test("release metadata prefers the highest final release with every required installer", () => {
  const info = describeReleases([
    release("1.1.0-rc.1", { published: "2026-12-03T00:00:00Z" }),
    release("1.0.0", { published: "2026-12-01T00:00:00Z" }),
    release("2.0.0", { published: "2026-12-04T00:00:00Z", draft: true }),
    release("1.2.0", { published: "2026-12-02T00:00:00Z", files: required.slice(1) }),
  ]);
  assert.equal(info.version, "1.0.0");
  assert.equal(info.html_url, "https://github.com/gehariharan/wasync/releases/tag/v1.0.0");
  assert.equal(info.checksums_url, "https://github.com/gehariharan/wasync/releases/download/v1.0.0/checksums.txt");
  assert.equal(info.downloads["windows-amd64"].size, 3);
});

test("the highest complete pre-release is used only when no final release is complete", () => {
  const info = describeReleases([
    release("1.0.0-preview.2", { published: "2026-12-02T00:00:00Z" }),
    release("1.0.0-preview.10", { published: "2026-12-03T00:00:00Z" }),
    release("0.9.0", { published: "2026-12-01T00:00:00Z", files: required.slice(1) }),
  ]);
  assert.equal(info.version, "1.0.0-preview.10");
  assert.equal(describeReleases([release("0.9.0", { published: "2026-12-01T00:00:00Z", files: required.slice(1) })]), null);
});
