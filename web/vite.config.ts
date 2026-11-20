import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

export default defineConfig({
	plugins: [
		sveltekit({
			compilerOptions: {
				// Force runes mode for the project, except for libraries. Can be removed in svelte 6.
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			// Build a static SPA that freeraidd serves directly (no Node.js on the NAS).
			// 200.html is the fallback freeraidd returns for client-side routes.
			adapter: adapter({ fallback: '200.html' })
		})
	],
	server: {
		// During `npm run dev`, forward API calls to a locally running freeraidd.
		proxy: { '/api': 'http://localhost:8080' }
	}
});
