<script module lang="ts">
	interface Line {
		old: number;
		new: number;
		kind: string;
		text: string;
	}
	interface RawHunk {
		header?: string;
		lines?: (string | object)[] | null;
	}
	/** Session and commit diffs name these fields with capitals. */
	const small = <T,>(o: object) => Object.fromEntries(Object.entries(o).map(([k, v]) => [k.toLowerCase(), v])) as T;
	// The server sends a hunk's lines either numbered or as plain diff text.
	function numbered(h: RawHunk): Line[] {
		const at = h.header?.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)/);
		let o = at ? +at[1] : 0;
		let n = at ? +at[2] : 0;
		// The patch ends with a line break, which is no line. A blank one has its mark.
		const text = (l: string | object | undefined) => (typeof l === 'object' ? small<Partial<Line>>(l).text : l);
		const lines = h.lines ?? [];
		return (text(lines.at(-1)) ? lines : lines.slice(0, -1)).map((l) => {
			if (typeof l !== 'string') {
				const line = small<Partial<Line>>(l);
				return { old: line.old ?? 0, new: line.new ?? 0, kind: line.kind ?? 'ctx', text: line.text ?? '' };
			}
			const mark = l[0];
			if (mark === '+') return { old: 0, new: at ? n++ : 0, kind: 'add', text: l };
			if (mark === '-') return { old: at ? o++ : 0, new: 0, kind: 'del', text: l };
			if (mark === '\\') return { old: 0, new: 0, kind: 'meta', text: l };
			return { old: at ? o++ : 0, new: at ? n++ : 0, kind: 'ctx', text: l };
		});
	}
</script>

<script lang="ts">
	import { get } from '#lib/api.ts';
	import { colorHunk } from '#lib/highlight.svelte.ts';
	import type { DiffFile } from '#lib/types.ts';
	import { Btn, Icon, Spinner } from '#lib/ui/index.ts';
	import DiffText from './DiffText.svelte';

	interface Props {
		f: DiffFile;
		id: string;
		url: string;
		viewed: boolean;
		onview: (on: boolean) => void;
		/** The file the keys act on. */
		current?: boolean;
	}
	let { f, id, url, viewed, onview, current }: Props = $props();
	const gate = $derived(
		f.binary ? 'Binary file' : f.generated ? 'Generated file' : f.status?.startsWith('D') ? 'Deleted file' : (f.adds ?? 0) + (f.dels ?? 0) > 500 ? 'Large change' : ''
	);
	// svelte-ignore state_referenced_locally
	let open = $state(!viewed);
	let hunks = $state.raw<{ header: string; lines: Line[] }[]>();
	let cut = $state(false);
	let error = $state('');
	let started = false;

	async function load() {
		started = true;
		error = '';
		try {
			const r = await get<{ hunks?: object[] | null; truncated?: boolean; error?: string }>(url);
			hunks = (r.hunks ?? []).map((raw) => {
				const h = small<RawHunk>(raw);
				return { header: h.header ?? '', lines: numbered(h) };
			});
			cut = !!r.truncated;
			error = r.error ?? '';
		} catch (err) {
			error = (err as Error).message;
		}
	}
	export function fold(shut = open) {
		open = !shut;
	}
	export function expand() {
		open = true;
		if (!started && !f.generated && !f.binary) void load();
	}
	function mark(on: boolean) {
		open = !on;
		onview(on);
	}
	const word = $derived(
		{ A: 'Added', D: 'Deleted', R: 'Renamed', C: 'Copied' }[f.status?.[0] ?? '']
	);
	function near(node: HTMLElement) {
		if (gate) return;
		const seen = new IntersectionObserver(
			(es) => {
				if (!started && es.some((e) => e.isIntersecting)) void load();
			},
			{ rootMargin: '600px' }
		);
		seen.observe(node);
		return () => seen.disconnect();
	}
</script>

<section {id} class={{ current }} {@attach near}>
	<header>
		<button type="button" aria-expanded={open} onclick={() => (open = !open)}>
			<Icon name={open ? 'down' : 'chev'} size={13} weight={2.4} />
			<span class="path">{#if f.oldPath && f.oldPath !== f.path}<span class="sec">Was {f.oldPath}, now </span>{/if}{f.path}</span>
		</button>
		{#if word}<span class="sec small">{word}</span>{/if}
		<span class="add nums">+{f.adds ?? 0}</span><span class="del nums">−{f.dels ?? 0}</span>
		<label><input type="checkbox" checked={viewed} onchange={(ev) => mark(ev.currentTarget.checked)} />Viewed</label>
	</header>
	{#if open}
		{#if error}
			<div class="say"><span>{error}</span><Btn onclick={load}>Try again</Btn></div>
		{:else if hunks}
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<div class="code" tabindex="0" role="region" aria-label="Changes in {f.path}">
				<table>
					<tbody>
						{#each hunks as h, i (i)}
							<tr class="hunk"><td colspan="3">{h.header}</td></tr>
							{const colors = $derived(colorHunk(f.path, h.lines.map((l) => l.text)))}
							{#each h.lines as l, j (j)}
								<tr class={l.kind}><td class="no">{l.old || ''}</td><td class="no">{l.new || ''}</td><td class="t">{#if l.kind === 'meta'}{l.text}{:else}<DiffText tokens={colors[j]} text={l.text} />{/if}</td></tr>
							{/each}
						{/each}
					</tbody>
				</table>
			</div>
			{#if !hunks.length}<div class="say sec">No text changes to show.</div>{/if}
			{#if cut}<div class="say sec">This file is longer than what is shown here.</div>{/if}
		{:else if gate}
			<div class="say"><span class="sec">{gate}</span>{#if !f.binary}<Btn onclick={load}>Show changes</Btn>{/if}</div>
		{:else}
			<div class="say wait"><Spinner /></div>
		{/if}
	{/if}
</section>

<style>
	section {
		border-top: 1px solid var(--line);
		scroll-margin-top: 64px;
	}
	header {
		display: flex;
		align-items: center;
		gap: 8px;
	}
	header button {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 8px;
		min-height: 48px;
		padding: 10px 0;
		border: 0;
		background: none;
		font-size: 15px;
		line-height: 20px;
		text-align: left;
	}
	header > span {
		font-size: 15px;
	}
	.current {
		box-shadow: inset 0 2px var(--ink);
	}
	label {
		display: flex;
		align-items: center;
		gap: 7px;
		min-height: 44px;
		padding-left: 6px;
		font-size: 15px;
		font-weight: 500;
	}
	label input {
		width: 20px;
		height: 20px;
		margin: 0;
		accent-color: var(--ink);
	}
	.path {
		overflow-wrap: anywhere;
		font-weight: 600;
	}
	/* Code goes from one edge of the screen to the other. */
	.code {
		margin-inline: calc(-1 * var(--bleed));
		padding-bottom: 14px;
		overflow-x: auto;
	}
	table {
		min-width: 100%;
		border-collapse: collapse;
		font-family: var(--mono);
		font-size: 13px;
		line-height: 20px;
	}
	td {
		padding: 0 8px;
		white-space: pre;
		tab-size: 4;
	}
	.no {
		width: 1px;
		text-align: right;
		color: var(--sec);
		-webkit-user-select: none;
		user-select: none;
	}
	.no + .no {
		padding-left: 0;
	}
	/* The screen of a phone has room for one number. */
	:global([data-ui='phone']) :is(.ctx, .add) .no:first-child,
	:global([data-ui='phone']) .del .no + .no {
		display: none;
	}
	.add {
		--tint: var(--ok);
	}
	.del {
		--tint: var(--stop);
	}
	tr.add,
	tr.del {
		background: color-mix(in srgb, var(--tint) 13%, transparent);
		color: var(--ink);
	}
	.hunk,
	.meta {
		color: var(--sec);
		/* Neither is part of the code that somebody copies. */
		-webkit-user-select: none;
		user-select: none;
	}
	.hunk td {
		padding-block: 8px 4px;
	}
	.say {
		display: flex;
		align-items: center;
		gap: 12px;
		padding: 4px 0 18px;
	}
	.wait {
		min-height: 120px;
		justify-content: center;
	}
	:global([data-ui='mac']) section {
		scroll-margin-top: 66px;
	}
	:global([data-ui='mac']) header button {
		min-height: 40px;
		font-size: 14px;
	}
	:global([data-ui='mac']) header > span,
	:global([data-ui='mac']) label {
		min-height: 0;
		font-size: 13px;
	}
	:global([data-ui='mac']) label input {
		width: 16px;
		height: 16px;
	}
	:global([data-ui='mac']) table {
		font-size: 12px;
		line-height: 19px;
	}
</style>
