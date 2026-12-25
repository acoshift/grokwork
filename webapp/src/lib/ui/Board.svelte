<script module lang="ts">
	import type { Tone } from '#lib/format.ts';

	export interface Col<T> {
		label: string;
		/** Share of the table's width. */
		width: number;
		text: (row: T) => string | undefined;
		/** Draws the text as a state. */
		status?: boolean;
		tone?: (row: T) => Tone | undefined;
		mono?: boolean;
		sort?: (row: T) => string | number;
		/** What the touch lists show for this column. false leaves it out. */
		list?: false | ((row: T) => string | undefined);
	}
</script>

<script lang="ts" generics="T">
	import { device } from '#lib/device.svelte.ts';
	import { open, to } from '#lib/nav.ts';
	import Icon from './Icon.svelte';
	import Status from './Status.svelte';

	// Records as a sortable table on the Mac and as an inset list on touch. The
	// first column is the record's name.
	interface Props {
		label: string;
		rows: T[];
		cols: Col<T>[];
		key: (row: T) => string;
		/** The record's own page, as an app path. */
		href?: (row: T) => string;
		/** Set when the page has a second pane that shows the picked row. */
		selected?: string;
		onselect?: (key: string) => void;
		/** Set to offer a checkbox per row. */
		checked?: string[];
		oncheck?: (keys: string[]) => void;
		canCheck?: (row: T) => boolean;
		/** Narrower than this, the table scrolls sideways. */
		min?: number;
	}
	let { label, rows, cols, key, href, selected, onselect, checked, oncheck, canCheck, min = 640 }: Props = $props();

	let by = $state(-1);
	let desc = $state(false);
	const sorted = $derived.by(() => {
		const col = cols[by];
		if (!col || !device.mac) return rows;
		const value = col.sort ?? ((r: T) => (col.text(r) ?? '').toLowerCase());
		const dir = desc ? -1 : 1;
		return rows.toSorted((a, b) => {
			const x = value(a),
				y = value(b);
			return x === y ? 0 : x < y ? -dir : dir;
		});
	});
	function sortBy(i: number) {
		if (by !== i) [by, desc] = [i, false];
		else if (!desc) desc = true;
		else by = -1;
	}

	const picks = $derived(!!onselect && !device.phone);
	const plainClick = (ev: MouseEvent) => ev.button === 0 && !ev.metaKey && !ev.ctrlKey && !ev.shiftKey && !ev.altKey;

	function follow(row: T) {
		if (href) void open(href(row));
	}
	function clickRow(ev: MouseEvent, row: T) {
		if (!plainClick(ev) || (ev.target as Element).closest('input, label')) return;
		ev.preventDefault();
		if (picks) onselect!(key(row));
		else follow(row);
	}
	function toggle(row: T) {
		const k = key(row);
		oncheck?.(checked!.includes(k) ? checked!.filter((c) => c !== k) : [...checked!, k]);
	}

	let table = $state<HTMLTableElement>();
	// Arrow keys move the selection the way a Mac table does; Return opens it.
	function keys(ev: KeyboardEvent, i: number) {
		if (ev.target !== ev.currentTarget) return;
		if (ev.key === 'Enter') {
			ev.preventDefault();
			follow(sorted[i]);
			return;
		}
		if (ev.key === ' ' && checked && (canCheck?.(sorted[i]) ?? true)) {
			ev.preventDefault();
			toggle(sorted[i]);
			return;
		}
		const step = { ArrowDown: 1, ArrowUp: -1 }[ev.key];
		const next = step && sorted[i + step];
		if (!next) return;
		ev.preventDefault();
		if (picks) onselect!(key(next));
		table?.tBodies[0].rows[i + step]?.focus();
	}
	const focusable = $derived(Math.max(0, picks ? sorted.findIndex((r) => key(r) === selected) : 0));

	const inList = (col: Col<T>, row: T) => (col.list === false ? undefined : (col.list ?? col.text)(row));
</script>

{#if device.mac}
	<div class="wrap">
		<table bind:this={table} aria-label={label} style:min-width="{min}px">
			<thead>
				<tr>
					{#if checked}<th class="check"><span class="sr">Pick</span></th>{/if}
					{#each cols as col, i (col.label)}
						<th scope="col" style:width="{col.width}%" aria-sort={by === i ? (desc ? 'descending' : 'ascending') : undefined}>
							<button type="button" class={{ on: by === i }} onclick={() => sortBy(i)}>
								{col.label}{#if by === i}<span class={['arrow', { asc: !desc }]}><Icon name="sort" size={12} weight={2.2} /></span>{/if}
							</button>
						</th>
					{/each}
				</tr>
			</thead>
			<tbody>
				{#each sorted as row, i (key(row))}
					{const k = $derived(key(row))}
					<!-- svelte-ignore a11y_click_events_have_key_events -->
					<tr
						class={{ selected: picks && selected === k, go: picks || !!href }}
						aria-selected={picks ? selected === k : undefined}
						tabindex={picks || href ? (i === focusable ? 0 : -1) : undefined}
						onclick={(ev) => clickRow(ev, row)}
						ondblclick={() => picks && follow(row)}
						onkeydown={(ev) => keys(ev, i)}
					>
						{#if checked}
							<td class="check">
								{#if canCheck?.(row) ?? true}<input type="checkbox" checked={checked.includes(k)} aria-label="Pick {cols[0].text(row)}" onchange={() => toggle(row)} />{/if}
							</td>
						{/if}
						{#each cols as col, c (col.label)}
							{const text = $derived(col.text(row))}
							<svelte:element this={c ? 'td' : 'th'} scope={c ? undefined : 'row'} class={{ mono: col.mono }} title={text}>
								{#if !text}<span class="none" aria-hidden="true">—</span>
								{:else if !c && href}<a href={to(href(row))} tabindex="-1">{text}</a>
								{:else if col.status}<Status {text} as={col.tone?.(row)} />
								{:else}{text}{/if}
							</svelte:element>
						{/each}
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{:else}
	<ul aria-label={label}>
		{#each sorted as row (key(row))}
			{const k = $derived(key(row))}
			<li class={{ selected: picks && selected === k }}>
				{#if checked}
					<label class="tick">
						{#if canCheck?.(row) ?? true}<input type="checkbox" checked={checked.includes(k)} aria-label="Pick {cols[0].text(row)}" onchange={() => toggle(row)} />{/if}
					</label>
				{/if}
				<svelte:element
					this={href ? 'a' : 'div'}
					class="hit"
					role={href ? undefined : 'presentation'}
					href={href ? to(href(row)) : undefined}
					aria-current={picks && selected === k ? 'true' : undefined}
					onclick={(ev: MouseEvent) => picks && clickRow(ev, row)}
				>
					<span class="body">
						<span class="title">{cols[0].text(row)}</span>
						<span class="meta">
							{#each cols.slice(1) as col (col.label)}
								{const text = $derived(inList(col, row))}
								{#if text}
									{#if col.status}<Status {text} as={col.tone?.(row)} />{:else}<span class={{ mono: col.mono }}>{text}</span>{/if}
								{/if}
							{/each}
						</span>
					</span>
					{#if href && !picks}<span class="chev"><Icon name="chev" size={14} weight={2.6} /></span>{/if}
				</svelte:element>
			</li>
		{/each}
	</ul>
{/if}

<style>
	.wrap {
		overflow-x: auto;
	}
	table {
		width: 100%;
		border-collapse: separate;
		border-spacing: 0;
		table-layout: fixed;
		font-variant-numeric: tabular-nums;
	}
	th,
	td {
		height: 32px;
		padding: 0 8px;
		border-bottom: 0.5px solid var(--line);
		font-weight: 400;
		text-align: left;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	th:first-child,
	td:first-child {
		padding-left: 18px;
	}
	th:last-child,
	td:last-child {
		padding-right: 18px;
	}
	td {
		color: var(--sec);
	}
	thead th {
		height: 26px;
		font-size: 11px;
		color: var(--sec);
	}
	thead button {
		display: inline-flex;
		align-items: center;
		gap: 2px;
		padding: 0;
		border: 0;
		background: none;
		font-weight: 500;
		color: inherit;
	}
	thead .on {
		font-weight: 600;
		color: var(--ink);
	}
	.arrow {
		display: flex;
	}
	.arrow.asc {
		rotate: 180deg;
	}
	th a {
		text-decoration: none;
	}
	.none {
		color: var(--ter);
	}
	.go {
		cursor: default;
	}
	tr:focus-visible {
		outline-offset: -3px;
	}
	@media (hover: hover) {
		tbody tr.go:not(.selected):hover {
			background: light-dark(rgba(0, 0, 0, 0.035), rgba(255, 255, 255, 0.045));
		}
	}
	tr.selected,
	tr.selected td,
	tr.selected :global(.status) {
		background: var(--ink);
		color: var(--onink);
	}
	th.check,
	td.check {
		width: 34px;
		padding-right: 0;
		text-overflow: clip;
	}
	input {
		width: 14px;
		height: 14px;
		margin: 0;
		accent-color: var(--ink);
		vertical-align: middle;
	}

	ul {
		padding: 0;
		list-style: none;
		border-radius: var(--radius);
		background: var(--cell);
		overflow: clip;
	}
	li {
		display: flex;
		align-items: stretch;
	}
	li + li {
		border-top: 0.5px solid var(--line);
	}
	li.selected {
		background: var(--sel);
	}
	.tick {
		display: flex;
		align-items: center;
		width: 46px;
		padding-left: 16px;
	}
	.tick input {
		width: 22px;
		height: 22px;
	}
	.hit {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 12px;
		padding: 11px 16px;
		text-decoration: none;
	}
	a.hit:active {
		background: var(--fill);
	}
	.body {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 5px;
	}
	.title {
		overflow-wrap: anywhere;
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 3;
		line-clamp: 3;
		overflow: hidden;
	}
	.meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px 8px;
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	.chev {
		display: flex;
		color: var(--ter);
	}
</style>
