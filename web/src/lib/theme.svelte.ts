// Light/dark theme (DESIGN_GUIDE.md R2, §6 step 5). Dark is the default.
// The choice is a per-viewer convenience kept in localStorage; app.html
// applies it before first paint so there is no flash of the wrong theme.

export type Theme = 'dark' | 'light';

const KEY = 'freeraid.theme';

function initial(): Theme {
	if (typeof document === 'undefined') return 'dark';
	return document.documentElement.dataset.theme === 'light' ? 'light' : 'dark';
}

export const theme = $state<{ value: Theme }>({ value: initial() });

export function setTheme(t: Theme) {
	theme.value = t;
	document.documentElement.dataset.theme = t;
	try {
		localStorage.setItem(KEY, t);
	} catch {
		// storage unavailable — the theme still applies for this page view
	}
}

export function toggleTheme() {
	setTheme(theme.value === 'dark' ? 'light' : 'dark');
}
