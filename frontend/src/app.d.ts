// See https://svelte.dev/docs/kit/types#app.d.ts
declare global {
	namespace App {}
}

declare module 'svelte/elements' {
	interface HTMLAttributes<T> {
		focusgroup?: string;
		focusgroupstart?: boolean | string;
	}
	interface HTMLInputAttributes {
		switch?: boolean;
	}
	interface HTMLDialogAttributes {
		closedby?: 'any' | 'closerequest' | 'none';
	}
}

export {};
