// Cloudflare configuration for the wasync site, deployed with `npm run deploy`
// (the cf CLI). Pages are static files in ./public (see wrangler.config.ts);
// worker.mjs answers the routes listed in runWorkerFirst.
import { bindings, defineConfig, triggers } from "cf/config";

export default defineConfig({
	worker: {
		name: "wasync-site",
		compatibilityDate: "2026-09-30",
		entrypoint: "worker.mjs",
		workersDev: false,
		assets: {
			runWorkerFirst: [
				"/watsagent/releases.json",
				"/watsagent/download",
				"/watsagent/download/*",
				"/wasync",
				"/wasync/*",
				"/downloads/wasync",
				"/downloads/wasync/*",
				"/downloads/watsagent",
				"/downloads/watsagent/*",
			],
		},
		triggers: [
			"gehariharan.com/watsagent",
			"gehariharan.com/watsagent/*",
			"www.gehariharan.com/watsagent",
			"www.gehariharan.com/watsagent/*",
			"gehariharan.com/wasync",
			"gehariharan.com/wasync/*",
			"www.gehariharan.com/wasync",
			"www.gehariharan.com/wasync/*",
			"gehariharan.com/downloads/watsagent",
			"gehariharan.com/downloads/watsagent/*",
			"gehariharan.com/downloads/wasync",
			"gehariharan.com/downloads/wasync/*",
			"www.gehariharan.com/downloads/wasync",
			"www.gehariharan.com/downloads/wasync/*",
		].map(pattern => triggers.fetch({ pattern, zone: "gehariharan.com" })),
		env: {
			ASSETS: bindings.assets(),
		},
	},
});
