// Adds the command line downloads to the built site (dist/): install-cli.sh, and a redirect of /cli/* to the bucket
// that the release uploads the binaries to (CLI_DOWNLOAD_URL). Cloudflare Pages and Netlify read dist/_redirects.
import { copyFileSync, appendFileSync, existsSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const dist = path.resolve(here, "../dist");
if (!existsSync(dist)) {
  console.error(`No ${dist}. Run \`astro build\` first.`);
  process.exit(2);
}
copyFileSync(path.resolve(here, "../../scripts/install-cli.sh"), path.join(dist, "install-cli.sh"));

const bucket = (process.env.CLI_DOWNLOAD_URL ?? "").replace(/\/+$/, "");
if (bucket) {
  appendFileSync(path.join(dist, "_redirects"), `/cli/* ${bucket}/cli/:splat 302\n`);
  console.log(`/cli/* redirects to ${bucket}/cli/`);
} else {
  console.warn("CLI_DOWNLOAD_URL is not set, so /cli/* has no downloads.");
}
