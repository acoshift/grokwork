import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { readdirSync, readFileSync } from 'node:fs';
import { defineConfig, type Plugin } from 'vite';

// The Go server embeds this directory and serves it at / (internal/web/web_app.go).
const out = '../internal/web/app/dist';
// `bun run dev` talks to a running grokwork. Cookies ignore the port, so a login
// there is a login here.
const backend = process.env.GROKWORK_URL ?? 'http://127.0.0.1:8787';

// What PDF.js reads by name while it draws: CJK character maps, fonts that a PDF does not
// bring along, and image decoders. The names are fixed, so the version is in the folder
// (ui/quick/pdf.ts builds the same address). QuickJS, which runs scripts, stays out.
const pdfData: Plugin = {
	name: 'pdf-data',
	generateBundle() {
		if (this.environment.name !== 'client') return;
		const from = new URL('node_modules/pdfjs-dist/', import.meta.url);
		const { version } = JSON.parse(readFileSync(new URL('package.json', from), 'utf8'));
		this.emitFile({ type: 'asset', fileName: `_app/immutable/pdfjs-${version}/LICENSE`, source: readFileSync(new URL('LICENSE', from)) });
		for (const dir of ['cmaps', 'standard_fonts', 'wasm', 'iccs']) {
			for (const file of readdirSync(new URL(dir, from))) {
				if (/quickjs|\.js$/i.test(file)) continue;
				this.emitFile({ type: 'asset', fileName: `_app/immutable/pdfjs-${version}/${dir}/${file}`, source: readFileSync(new URL(`${dir}/${file}`, from)) });
			}
		}
	}
};

export default defineConfig({
	plugins: [
		pdfData,
		sveltekit({
			adapter: adapter({ pages: out, assets: out, fallback: 'index.html' })
		})
	],
	server: {
		proxy: Object.fromEntries(['/api', '/events', '/login', '/logout', '/auth', '/account/link', '/account/unlink', '/static', '/manifest.webmanifest'].map((p) => [p, backend]))
	}
});
