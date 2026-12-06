/**
 * Надёжное копирование текста в буфер обмена.
 * Работает как в HTTPS (navigator.clipboard), так и на роутере по HTTP (http://192.168.1.1:7780),
 * включая открытые <dialog>.showModal() (временный textarea монтируется внутрь контейнера диалога,
 * чтобы браузерный top-layer focus trap не блокировал выделение и execCommand('copy')).
 */
export async function copyText(text: string, container?: HTMLElement | null): Promise<boolean> {
	if (!text) return false;

	if (
		typeof navigator !== 'undefined' &&
		navigator.clipboard?.writeText &&
		typeof window !== 'undefined' &&
		window.isSecureContext
	) {
		try {
			await navigator.clipboard.writeText(text);
			return true;
		} catch {
			// Переходим к fallback-методу ниже.
		}
	}

	if (typeof document === 'undefined') return false;
	const root = container ?? document.body;
	const ta = document.createElement('textarea');
	ta.value = text;
	ta.setAttribute('readonly', '');
	ta.style.position = 'fixed';
	ta.style.top = '0';
	ta.style.left = '0';
	ta.style.width = '1px';
	ta.style.height = '1px';
	ta.style.padding = '0';
	ta.style.border = '0';
	ta.style.opacity = '0';
	ta.style.pointerEvents = 'none';

	root.appendChild(ta);
	try {
		ta.focus({ preventScroll: true });
		ta.select();
		ta.setSelectionRange(0, text.length);
		return document.execCommand('copy');
	} catch {
		return false;
	} finally {
		if (ta.parentNode === root) {
			root.removeChild(ta);
		}
	}
}
