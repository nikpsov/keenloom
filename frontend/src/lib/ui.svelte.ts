export type IconStyle = 'color' | 'strict';

const KEY_COMPACT = 'keenloom-ui-compact';
const KEY_SUMMARY = 'keenloom-ui-summary';
const KEY_COLLAPSE = 'keenloom-ui-sidebar-collapsed';
const KEY_ICONS = 'keenloom-ui-icon-style';

function readBool(key: string, fallback: boolean): boolean {
	try {
		const v = localStorage.getItem(key);
		if (v === '1') return true;
		if (v === '0') return false;
	} catch {
		// ignore
	}
	return fallback;
}

function readIcons(): IconStyle {
	try {
		const v = localStorage.getItem(KEY_ICONS);
		if (v === 'strict' || v === 'color') return v;
	} catch {
		// ignore
	}
	return 'color';
}

function createUIStore() {
	let compact = $state<boolean>(typeof window === 'undefined' ? false : readBool(KEY_COMPACT, false));
	let showSummary = $state<boolean>(typeof window === 'undefined' ? true : readBool(KEY_SUMMARY, true));
	let sidebarCollapsed = $state<boolean>(typeof window === 'undefined' ? false : readBool(KEY_COLLAPSE, false));
	let iconStyle = $state<IconStyle>(typeof window === 'undefined' ? 'color' : readIcons());

	function syncDOM() {
		if (typeof document === 'undefined') return;
		document.body.classList.toggle('kl-compact', compact);
		document.body.classList.toggle('kl-hide-summary', !showSummary);
		document.body.classList.toggle('kl-icons-strict', iconStyle === 'strict');
	}

	function setCompact(v: boolean) {
		compact = v;
		try {
			localStorage.setItem(KEY_COMPACT, v ? '1' : '0');
		} catch {
			// ignore
		}
		syncDOM();
	}

	function setShowSummary(v: boolean) {
		showSummary = v;
		try {
			localStorage.setItem(KEY_SUMMARY, v ? '1' : '0');
		} catch {
			// ignore
		}
		syncDOM();
	}

	function setSidebarCollapsed(v: boolean) {
		sidebarCollapsed = v;
		try {
			localStorage.setItem(KEY_COLLAPSE, v ? '1' : '0');
		} catch {
			// ignore
		}
	}

	function setIconStyle(v: IconStyle) {
		iconStyle = v;
		try {
			localStorage.setItem(KEY_ICONS, v);
		} catch {
			// ignore
		}
		syncDOM();
	}

	function init() {
		syncDOM();
	}

	return {
		get compact() {
			return compact;
		},
		get showSummary() {
			return showSummary;
		},
		get sidebarCollapsed() {
			return sidebarCollapsed;
		},
		get iconStyle() {
			return iconStyle;
		},
		setCompact,
		setShowSummary,
		setSidebarCollapsed,
		setIconStyle,
		init
	};
}

export const ui = createUIStore();
