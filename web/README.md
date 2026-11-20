# freeRaid web UI

SvelteKit (Svelte 5, TypeScript), built as a static SPA that `freeraidd` serves.

```bash
npm run dev      # hot reload on :5173, /api proxied to freeraidd on :8080
npm run check    # type check
npm run build    # static output in build/ (fallback page: 200.html)
```

Usually you run these through the top-level `Makefile` (`make dev-web`, `make build-web`).
API types live in `src/lib/api.ts` and mirror the Go structs.
