export type ThemeMode = 'system' | 'light' | 'dark';

const STORAGE_KEY = 'keenloom-color-scheme';

function readStored(): ThemeMode {
	try {
		const v = localStorage.getItem(STORAGE_KEY);
		if (v === 'light' || v === 'dark') return v;
	} catch {
		// ignore storage errors
	}
	return 'system';
}

function createThemeStore() {
	let mode = $state<ThemeMode>(typeof window === 'undefined' ? 'system' : readStored());
	let systemDark = $state<boolean>(
		typeof window === 'undefined' ? false : window.matchMedia('(prefers-color-scheme: dark)').matches
	);

	const effective = $derived<'light' | 'dark'>(
		mode === 'system' ? (systemDark ? 'dark' : 'light') : mode
	);

	function applyMeta(next: ThemeMode) {
		if (typeof document === 'undefined') return;
		const meta = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
		if (meta) {
			meta.content = next === 'system' ? 'light dark' : next;
		}
	}

	function set(next: ThemeMode) {
		mode = next;
		try {
			if (next === 'system') localStorage.removeItem(STORAGE_KEY);
			else localStorage.setItem(STORAGE_KEY, next);
		} catch {
			// ignore
		}
		applyMeta(next);
	}

	function toggleQuick() {
		const target: 'light' | 'dark' = effective === 'dark' ? 'light' : 'dark';
		const sys: 'light' | 'dark' = systemDark ? 'dark' : 'light';
		set(target === sys ? 'system' : target);
	}

	function init(): () => void {
		if (typeof window === 'undefined') return () => {};
		const mql = window.matchMedia('(prefers-color-scheme: dark)');
		const onMql = (e: MediaQueryListEvent) => {
			systemDark = e.matches;
		};
		const onStorage = (e: StorageEvent) => {
			if (e.key === STORAGE_KEY) {
				mode = readStored();
				applyMeta(mode);
			}
		};
		applyMeta(mode);
		mql.addEventListener('change', onMql);
		window.addEventListener('storage', onStorage);
		return () => {
			mql.removeEventListener('change', onMql);
			window.removeEventListener('storage', onStorage);
		};
	}

	return {
		get mode() {
			return mode;
		},
		get systemDark() {
			return systemDark;
		},
		get effective() {
			return effective;
		},
		set,
		toggleQuick,
		init
	};
}

export const theme = createThemeStore();
