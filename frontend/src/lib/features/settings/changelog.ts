export type MdToken = {
	kind: 'text' | 'bold' | 'code' | 'link';
	text: string;
	href?: string;
	/** Вложенные токены для `bold` и `link` (например, `**[ссылка](url)**` или `**текст с `кодом`**`). */
	children?: MdToken[];
};

/** Пункт списка; `sub` — вложенные (с отступом) пункты. */
export interface ChangelogItem {
	tokens: MdToken[];
	sub: MdToken[][];
}

export interface ChangelogGroup {
	title: string;
	paragraphs: MdToken[][];
	items: ChangelogItem[];
}

export interface ChangelogSection {
	heading: string;
	paragraphs: MdToken[][];
	groups: ChangelogGroup[];
	items: ChangelogItem[];
}

const INLINE_RE = /(`[^`]+`|\*\*.+?\*\*|\[[^\]]+\]\(https?:\/\/[^)\s]+\))/g;

/**
 * Разбирает inline-разметку Markdown (`**bold**`, `` `code` ``, `[text](https://...)`) в дерево токенов.
 * `bold` и `link` могут содержать друг друга и `code`; внутри `code` разметка не разбирается.
 */
export function tokenizeMdInline(input: string): MdToken[] {
	const out: MdToken[] = [];
	const re = new RegExp(INLINE_RE.source, 'g');
	let last = 0;
	let m: RegExpExecArray | null;
	while ((m = re.exec(input)) !== null) {
		if (m.index > last) {
			out.push({ kind: 'text', text: input.slice(last, m.index) });
		}
		const tok = m[0];
		if (tok.startsWith('**')) {
			const inner = tok.slice(2, -2);
			out.push({ kind: 'bold', text: inner, children: tokenizeMdInline(inner) });
		} else if (tok.startsWith('`')) {
			out.push({ kind: 'code', text: tok.slice(1, -1) });
		} else {
			const sep = tok.lastIndexOf('](');
			const label = tok.slice(1, sep);
			out.push({
				kind: 'link',
				text: label,
				href: tok.slice(sep + 2, -1),
				children: tokenizeMdInline(label)
			});
		}
		last = re.lastIndex;
	}
	if (last < input.length) {
		out.push({ kind: 'text', text: input.slice(last) });
	}
	return out;
}

/**
 * Парсит `CHANGELOG.md` в структурированные секции с заранее токенизированными строками,
 * чтобы шаблон не выполнял повторный regex-парсинг при каждом ре-рендере.
 * Пункты с отступом (2+ пробела) становятся вложенными в предыдущий пункт.
 */
export function parseChangelog(markdown: string): ChangelogSection[] {
	if (!markdown) return [];
	const sections: ChangelogSection[] = [];
	let curSec: ChangelogSection | null = null;
	let curGroup: ChangelogGroup | null = null;

	for (const rawLine of markdown.split(/\r?\n/)) {
		const line = rawLine.trim();
		if (!line) continue;
		const indented = /^(\t| {2,})/.test(rawLine);
		if (line.startsWith('## ')) {
			curSec = { heading: line.slice(3).trim(), paragraphs: [], groups: [], items: [] };
			curGroup = null;
			sections.push(curSec);
		} else if (line.startsWith('### ') && curSec) {
			curGroup = { title: line.slice(4).trim(), paragraphs: [], items: [] };
			curSec.groups.push(curGroup);
		} else if (/^[-*+] /.test(line) && curSec) {
			const tokens = tokenizeMdInline(line.slice(2).trim());
			const target = curGroup ? curGroup.items : curSec.items;
			if (indented && target.length > 0) {
				target[target.length - 1].sub.push(tokens);
			} else {
				target.push({ tokens, sub: [] });
			}
		} else if (curSec && !line.startsWith('#')) {
			const tokens = tokenizeMdInline(line);
			if (curGroup) curGroup.paragraphs.push(tokens);
			else curSec.paragraphs.push(tokens);
		}
	}

	// Убираем пустые секции (например, пустой [Unreleased] на стабильной ветке main)
	return sections
		.map((s) => ({
			...s,
			groups: s.groups.filter((g) => g.items.length > 0 || g.paragraphs.length > 0)
		}))
		.filter((s) => s.items.length > 0 || s.paragraphs.length > 0 || s.groups.length > 0);
}

type Semver = [number, number, number];

export function isUnreleasedHeading(heading: string): boolean {
	return /^\[?unreleased\]?/i.test(heading.trim());
}

/** Заголовок секции для UI: `[Unreleased]` — это изменения dev-ветки, ещё не вошедшие в релиз. */
export function displayHeading(heading: string): string {
	return isUnreleasedHeading(heading) ? 'В разработке (dev)' : heading;
}

/** Достаёт `X.Y.Z` из строки вида `[0.2.4] — 2026-12-15`, `0.2.4~dev.3` или `v0.2.4`; иначе `null`. */
export function parseSemver(input: string): Semver | null {
	const m = /^\s*\[?v?(\d+)\.(\d+)\.(\d+)/.exec(input);
	return m ? [Number(m[1]), Number(m[2]), Number(m[3])] : null;
}

function cmpSemver(a: Semver, b: Semver): number {
	for (let i = 0; i < 3; i++) {
		if (a[i] !== b[i]) return a[i] - b[i];
	}
	return 0;
}

/**
 * Оставляет только актуальные для пользователя секции:
 * - есть обновление: версии `current < v <= latest` (+ `[Unreleased]` для dev-ветки);
 * - обновления нет: только секция установленной версии (самая свежая `v <= current`).
 * Если версии не удалось разобрать или фильтр ничего не оставил — возвращает все секции.
 */
export function filterChangelogForUser(
	sections: ChangelogSection[],
	currentVersion: string,
	latestVersion: string,
	updateAvailable: boolean
): ChangelogSection[] {
	const current = parseSemver(currentVersion);
	if (!current) return sections;
	const latest = parseSemver(latestVersion) ?? current;

	const versioned = sections
		.map((s) => ({ s, v: parseSemver(s.heading) }))
		.filter((x): x is { s: ChangelogSection; v: Semver } => x.v !== null);

	let picked: ChangelogSection[];
	if (updateAvailable) {
		picked = sections.filter((s) => {
			if (isUnreleasedHeading(s.heading)) return true;
			const v = parseSemver(s.heading);
			return v !== null && cmpSemver(v, current) > 0 && cmpSemver(v, latest) <= 0;
		});
	} else if (/-/.test(currentVersion) && sections.some((s) => isUnreleasedHeading(s.heading))) {
		// dev-сборка: изменения ещё не вошли в релиз и лежат в [Unreleased].
		picked = sections.filter((s) => isUnreleasedHeading(s.heading));
	} else {
		const installed = versioned.filter((x) => cmpSemver(x.v, current) <= 0).sort((a, b) => cmpSemver(b.v, a.v))[0];
		picked = installed ? [installed.s] : [];
	}
	return picked.length > 0 ? picked : sections;
}
