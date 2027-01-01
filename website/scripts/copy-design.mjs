// Gathers the site's shared files into public/watsagent/ui/ (git-ignored) before
// every dev run and deploy: the typeface and icon come from the app, and the two
// stylesheets from design/, which hold the site's own look. The app's screens
// have their own stylesheets (internal/api/webassets).
import { copyFileSync, mkdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const site = join(dirname(fileURLToPath(import.meta.url)), "..");
const app = join(site, "..", "internal", "api", "webassets");
const design = join(site, "design");
const target = join(site, "public", "watsagent", "ui");
const files = [
  [design, "tokens.css"],
  [design, "components.css"],
  [app, "inter.woff2"],
  [app, "inter-license.txt"],
  [app, "icon.svg"],
];

mkdirSync(target, { recursive: true });
for (const [source, file] of files) copyFileSync(join(source, file), join(target, file));
console.log(`design system: copied ${files.length} files to public/watsagent/ui`);
