<script lang="ts">
	import { tick } from 'svelte';
	import { findFiles, load, lookUp, search, wanted, type MentionRow, type Wanted } from '#lib/mentions.ts';
	import Icon from './Icon.svelte';
	import type { IconName } from './icons';
	import Status from './Status.svelte';

	// The list that opens while somebody types # in a text area, as in a code editor,
	// / for a skill, and @ for a file.
	// Control-Space opens it anywhere, and so does Option-Escape, because macOS takes
	// Control-Space for itself where there are several keyboards.
	interface Props {
		box?: HTMLTextAreaElement;
		project: string;
		/** A session, whose own files count too. */
		session?: string;
		/** For a message that a person reads and not an agent: no skills and no files. */
		people?: boolean;
	}
	let { box, project, session, people }: Props = $props();

	const id = $props.id();
	const icons: Record<string, IconName> = { pr: 'pull', issue: 'issue', case: 'cases', session: 'sessions', skill: 'bolt', file: 'code' };
	let pop: HTMLDivElement;
	let now = $state.raw<Wanted>();
	let forced = false;
	// Where the list was closed with Escape. It stays closed for that word.
	let closed = -1;
	let rows = $state.raw<MentionRow[]>([]);
	let known = $state.raw<MentionRow[]>([]); // skills
	let files = $state.raw<MentionRow[]>([]);
	let found = $state.raw<MentionRow>();
	let loading = $state(false);
	let loadingSkills = $state(false);
	let loadingFiles = $state(false);
	let at = $state(0);

	const fits = $derived(now ? search(now.by === '/' ? known : now.by === '@' ? files : now.by ? rows : [...rows, ...known], now) : []);
	const list = $derived(found && !fits.some((r) => r.ref === found!.ref) ? [found, ...fits] : fits);
	const open = $derived(!!now && (list.length > 0 || (now.by === '/' ? loadingSkills : now.by === '@' ? loadingFiles : loading)));

	function close() {
		now = undefined;
		forced = false;
	}

	function look() {
		if (!box || box.selectionStart !== box.selectionEnd || document.activeElement !== box) return close();
		const w = wanted(box.value.slice(0, box.selectionStart), forced);
		if (!w || (people && (w.by === '/' || w.by === '@')) || (w.from === closed && !forced)) {
			if (!w) closed = -1;
			return close();
		}
		// The caret also moves without a change of the word.
		if (w.from === now?.from && w.q === now.q && w.repo === now.repo && w.by === now.by) return;
		at = 0;
		if (!now) {
			void read();
			if (!people) void readSkills();
		}
		now = w;
		ask(w);
	}

	async function read() {
		const from = load(project);
		loading = !rows.length;
		try {
			const first = await from.rows;
			rows = first;
			const known = new Set(first.map((r) => r.ref));
			rows = [...first, ...((await from.issues) ?? []).filter((r) => !known.has(r.ref))];
		} catch {
			// Without the list the message can still be written.
		}
		loading = false;
	}

	async function readSkills() {
		loadingSkills = !known.length;
		known = await load(project).skills.catch(() => known);
		loadingSkills = false;
	}

	let timer: ReturnType<typeof setTimeout> | undefined;
	function ask(w: Wanted) {
		clearTimeout(timer);
		found = undefined;
		if (w.by === '@') return askFiles(w);
		if (w.by !== '#' || !/^[1-9]\d{0,6}$/.test(w.q)) return;
		const ref = `${w.repo}#${w.q}`;
		timer = setTimeout(async () => {
			if (rows.some((r) => r.ref?.toLowerCase() === ref.toLowerCase())) return;
			const row = await lookUp(project, ref).catch(() => undefined);
			if (now?.q === w.q && now.from === w.from) found = row;
		}, 300);
	}

	// Files are searched on the server. Until the answer is there, those of the last one
	// that still fit stay.
	let asked = 0;
	function askFiles(w: Wanted) {
		const n = ++asked;
		loadingFiles = true;
		timer = setTimeout(
			async () => {
				const got = await findFiles(project, w.q, session).catch(() => undefined);
				if (n !== asked) return;
				files = got ?? [];
				loadingFiles = false;
			},
			w.q ? 120 : 0
		);
	}

	function choose(row: MentionRow) {
		if (!box || !now) return;
		const end = box.selectionStart;
		const after = box.value.slice(end);
		box.focus();
		box.setSelectionRange(now.from, end);
		const text = row.insert + (/^[\s.,;:!?)]/.test(after) ? '' : ' ');
		// Unlike a new value, this can be undone.
		if (!document.execCommand('insertText', false, text)) {
			box.setRangeText(text, now.from, end, 'end');
			box.dispatchEvent(new Event('input', { bubbles: true }));
		}
		close();
	}

	function key(ev: KeyboardEvent) {
		if (ev.isComposing) return;
		if ((ev.code === 'Space' && ev.ctrlKey && !ev.metaKey) || (ev.key === 'Escape' && ev.altKey)) {
			forced = true;
			closed = -1;
			look();
		} else if (!open) return;
		else if (ev.key === 'Escape') {
			closed = now!.from;
			close();
		} else if (list.length && (ev.key === 'ArrowDown' || ev.key === 'ArrowUp')) {
			at = (at + (ev.key === 'ArrowDown' ? 1 : -1) + list.length) % list.length;
			void tick().then(() => pop.querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' }));
		} else if (list.length && (ev.key === 'Enter' || ev.key === 'Tab') && !ev.metaKey && !ev.ctrlKey && !ev.shiftKey) choose(list[Math.min(at, list.length - 1)]);
		else return;
		ev.preventDefault();
		ev.stopImmediatePropagation();
	}

	$effect(() => {
		const el = box;
		if (!el) return;
		const moved = () => {
			if (now) look();
		};
		// Not at once: a sheet that closes takes the focus away while the page is being
		// drawn, and nothing may change then.
		const gone = () => queueMicrotask(close);
		el.addEventListener('keydown', key, { capture: true });
		el.addEventListener('input', look);
		el.addEventListener('blur', gone);
		// Also for a caret that moved without typing.
		document.addEventListener('selectionchange', moved);
		return () => {
			clearTimeout(timer);
			el.removeEventListener('keydown', key, { capture: true });
			el.removeEventListener('input', look);
			el.removeEventListener('blur', gone);
			document.removeEventListener('selectionchange', moved);
		};
	});

	// Over the text area, or under it where there is more room.
	function place() {
		if (!box || !open) return;
		const a = (box.closest('[data-box]') ?? box).getBoundingClientRect();
		const v = visualViewport;
		const top = v?.offsetTop ?? 0;
		const over = a.top - top - 14;
		const under = top + (v?.height ?? innerHeight) - a.bottom - 14;
		const up = over >= under || over > 320;
		pop.style.left = `${a.left}px`;
		pop.style.width = `${a.width}px`;
		pop.style.maxHeight = `${Math.max(96, Math.min(320, up ? over : under))}px`;
		pop.style.top = `${up ? a.top - 6 : a.bottom + 6}px`;
		pop.style.translate = up ? '0 -100%' : 'none';
	}
	$effect(() => {
		if (!open) {
			if (pop.matches(':popover-open')) pop.hidePopover();
			return;
		}
		void list;
		if (!pop.matches(':popover-open')) pop.showPopover();
		place();
		const re = () => place();
		addEventListener('scroll', re, { capture: true, passive: true });
		visualViewport?.addEventListener('resize', re);
		visualViewport?.addEventListener('scroll', re);
		return () => {
			removeEventListener('scroll', re, { capture: true });
			visualViewport?.removeEventListener('resize', re);
			visualViewport?.removeEventListener('scroll', re);
		};
	});
	$effect(() => {
		if (!box) return;
		box.setAttribute('aria-autocomplete', 'list');
		box.setAttribute('aria-controls', id);
		if (open && list.length) box.setAttribute('aria-activedescendant', `${id}-${at}`);
		else box.removeAttribute('aria-activedescendant');
	});

	/** Types a #, / or @ for somebody without a keyboard that has one close by. */
	export function start(sign: '#' | '/' | '@') {
		if (!box) return;
		box.focus();
		closed = -1;
		const before = box.value.slice(0, box.selectionStart);
		document.execCommand('insertText', false, /[^\s(]$/.test(before) ? ' ' + sign : sign);
		look();
	}
</script>

<!-- Not on the bound rows: pressing one must not take the focus, or the phone's keyboard goes. -->
<div bind:this={pop} {id} popover="manual" role="listbox" aria-label="Suggestions" tabindex="-1" onpointerdown={(ev) => ev.preventDefault()} onmousedown={(ev) => ev.preventDefault()}>
	{#if open}
		{#each list as r, i (r.kind + r.insert)}
			<!-- svelte-ignore a11y_click_events_have_key_events -->
			<div class={['row', { named: r.kind === 'skill' || r.kind === 'file' }]} id="{id}-{i}" role="option" tabindex="-1" aria-selected={i === at} onclick={() => choose(r)}>
				<Icon name={icons[r.kind] ?? 'issue'} size={16} />
				{#if r.ref}<span class="ref nums trunc">{r.ref}</span>{/if}
				<span class="title trunc">{r.title}</span>
				{#if r.kind === 'skill' || r.kind === 'file'}<span class="status from trunc">{r.status}</span>{:else}<span class="status"><Status text={r.status} as={r.tone} /></span>{/if}
			</div>
		{:else}
			<p>Loading…</p>
		{/each}
	{/if}
</div>

<style>
	[popover] {
		position: fixed;
		inset: auto;
		margin: 0;
		overflow-y: auto;
		overscroll-behavior: contain;
		padding: 5px;
		border: 0;
		border-radius: 18px;
		background: var(--menu);
		color: var(--ink);
		-webkit-backdrop-filter: blur(24px);
		backdrop-filter: blur(24px);
		box-shadow:
			0 0 0 0.5px var(--line),
			0 10px 34px rgba(0, 0, 0, 0.24);
		font-size: 15px;
	}
	/* Two lines on a phone, where the title needs the whole width. */
	.row {
		display: grid;
		grid-template: 'icon title title' auto 'icon ref status' auto / auto auto 1fr;
		align-items: center;
		gap: 2px 8px;
		padding: 7px 12px 8px 10px;
		border-radius: 13px;
		cursor: pointer;
		-webkit-tap-highlight-color: transparent;
	}
	.row[aria-selected='true'] {
		background: var(--fill);
	}
	.row > :global(svg) {
		grid-area: icon;
		color: var(--sec);
	}
	.title {
		grid-area: title;
		min-width: 0;
	}
	.ref {
		grid-area: ref;
		font-size: 13px;
		font-weight: 600;
	}
	.status {
		grid-area: status;
	}
	/* A skill and a file are known by their names. */
	.named {
		grid-template: 'icon ref status' auto 'icon title title' auto / auto 1fr auto;
	}
	.named .ref {
		font-size: 15px;
	}
	.named .title,
	.from {
		color: var(--sec);
		font-size: 13px;
	}
	.row:not(:has(.ref)) .status {
		grid-column: 2 / -1;
	}
	p {
		padding: 10px 12px;
		color: var(--sec);
	}
	:global([data-ui='mac']) [popover] {
		border-radius: 10px;
		font-size: 13px;
	}
	:global([data-ui='mac']) .row {
		display: flex;
		min-height: 28px;
		padding: 3px 8px;
		border-radius: 6px;
	}
	:global([data-ui='mac']) .ref {
		flex: none;
		font-size: inherit;
	}
	:global([data-ui='mac']) .named .title,
	:global([data-ui='mac']) .from {
		font-size: 12px;
	}
	:global([data-ui='mac']) .title {
		flex: 1;
	}
	@media (hover: hover) {
		.row:hover {
			background: var(--fill);
		}
	}
</style>
