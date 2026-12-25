import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

// The Go server embeds this directory and serves it at / (internal/web/web_app.go).
const out = '../internal/web/app/dist';
// `npm run dev` talks to a running grokwork. Cookies ignore the port, so a login
// there is a login here.
const backend = process.env.GROKWORK_URL ?? 'http://127.0.0.1:8787';

export default defineConfig({
	plugins: [
		sveltekit({
			adapter: adapter({ pages: out, assets: out, fallback: 'index.html' })
		})
	],
	server: {
		proxy: Object.fromEntries(['/api', '/events', '/login', '/logout', '/auth', '/account/link', '/account/unlink', '/static', '/manifest.webmanifest'].map((p) => [p, backend]))
	}
});
