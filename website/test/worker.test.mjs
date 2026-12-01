import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import worker from "../worker.mjs";

const github = "https://github.com/gehariharan/wasync";
const bakedRelease = JSON.parse(readFileSync(new URL("../public/watsagent/releases.json", import.meta.url), "utf8"));

async function get(path, { method = "GET", release = bakedRelease } = {}) {
  const assetRequests = [];
  const assets = {
    fetch: async request => {
      assetRequests.push(new URL(request.url).pathname);
      if (new URL(request.url).pathname === "/watsagent/releases.json") {
        return Response.json(release);
      }
      return new Response(`static ${new URL(request.url).pathname}`, { status: 200 });
    },
  };
  const response = await worker.fetch(
    new Request(`https://gehariharan.com${path}`, { method }),
    { ASSETS: assets },
  );
  return { response, assetRequests };
}

test("the old address and the bare download folder lead to the install options", async () => {
  for (const path of ["/downloads/wasync", "/downloads/wasync/", "/downloads/wasync/mac", "/watsagent/download", "/watsagent/download/"]) {
    const { response } = await get(path);
    assert.equal(response.status, 301, path);
    assert.equal(response.headers.get("Location"), "https://gehariharan.com/watsagent/installoptions/", path);
  }
});

test("the old /wasync pages move to /watsagent and keep the query", async () => {
  for (const [path, target] of [
    ["/wasync", "https://gehariharan.com/watsagent/"],
    ["/wasync/", "https://gehariharan.com/watsagent/"],
    ["/wasync?ref=x", "https://gehariharan.com/watsagent/?ref=x"],
    ["/wasync/?ref=x", "https://gehariharan.com/watsagent/?ref=x"],
    ["/wasync/download", "https://gehariharan.com/watsagent/installoptions/"],
    ["/wasync/download/", "https://gehariharan.com/watsagent/installoptions/"],
    ["/wasync/installoptions/", "https://gehariharan.com/watsagent/installoptions/"],
    ["/wasync/installoptions/?ref=old#linux", "https://gehariharan.com/watsagent/installoptions/?ref=old"],
    ["/wasync/download/mac-arm64?x=1", "https://gehariharan.com/watsagent/download/mac-arm64?x=1"],
  ]) {
    const { response } = await get(path);
    assert.equal(response.status, 301, path);
    assert.equal(response.headers.get("Location"), target, path);
  }
});

test("pages and unknown download names are static files", async () => {
  for (const path of ["/watsagent/", "/watsagent/installoptions/", "/watsagent/app.js", "/watsagent/download/nope", "/watsagent/download/constructor"]) {
    const { response } = await get(path);
    assert.equal(await response.text(), `static ${path}`, path);
  }
});

test("releases.json is served from the baked release data", async () => {
  const { response, assetRequests } = await get("/watsagent/releases.json");
  assert.equal(response.status, 200);
  assert.equal(response.headers.get("Content-Type"), "application/json; charset=utf-8");
  assert.deepEqual(await response.json(), bakedRelease);
  assert.deepEqual(assetRequests, ["/watsagent/releases.json"]);
});

test("macOS and Windows downloads redirect to their baked release assets", async () => {
  for (const key of ["mac-arm64", "windows-amd64"]) {
    const { response, assetRequests } = await get(`/watsagent/download/${key}`);
    assert.equal(response.status, 302);
    assert.equal(response.headers.get("Location"), bakedRelease.downloads[key].url);
    assert.deepEqual(assetRequests, ["/watsagent/releases.json"]);
  }
});

test("a download key with no file in the baked release opens the releases list", async () => {
  const incomplete = { ...bakedRelease, downloads: { ...bakedRelease.downloads } };
  delete incomplete.downloads["mac-arm64"];
  const { response } = await get("/watsagent/download/mac-arm64", { release: incomplete });
  assert.equal(response.status, 302);
  assert.equal(response.headers.get("Location"), `${github}/releases`);
});

test("only GET and HEAD reach the release routes", async () => {
  const { response, assetRequests } = await get("/watsagent/releases.json", { method: "POST" });
  assert.equal(response.status, 405);
  assert.deepEqual(assetRequests, []);
});
