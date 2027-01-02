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

	// Records as a sortable table on the Mac and as a list on touch. The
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
		/** Set to offer a checkbox per row. A click then picks the row and does not open it. */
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
		if (checked) toggle(row);
		else if (picks) onselect!(key(row));
		else follow(row);
	}
	function toggle(row: T) {
		if (!(canCheck?.(row) ?? true)) return;
		const k = key(row);
		oncheck?.(checked!.includes(k) ? checked!.filter((c) => c !== k) : [...checked!, k]);
	}

	let table = $state<HTMLTableElement>();
	// Arrow keys move the selection the way a Mac table does; Return opens it.
	function keys(ev: KeyboardEvent, i: number) {
		if (ev.target !== ev.currentTarget) return;
		if (ev.key === 'Enter') {
			ev.preventDefault();
			if (checked) toggle(sorted[i]);
			else follow(sorted[i]);
			return;
		}
		if (ev.key === ' ' && checked) {
			ev.preventDefault();
			toggle(sorted[i]);
			return;
		}
		const step = { ArrowDown: 1, ArrowUp: -1 }[ev.key];
		const next = step && sorted[i + step];
		if (!next) return;
		ev.preventDefault();
		if (picks && !checked) onselect!(key(next));
		table?.tBodies[0].rows[i + step]?.focus();
	}
	const focusable = $derived(Math.max(0, picks ? sorted.findIndex((r) => key(r) === selected) : 0));

	const filled = (k: string) => (checked ? checked.includes(k) : picks && selected === k);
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
						class={{ selected: filled(k), go: picks || !!href }}
						aria-selected={checked || picks ? filled(k) : undefined}
						tabindex={picks || href ? (i === focusable ? 0 : -1) : undefined}
						onclick={(ev) => clickRow(ev, row)}
						ondblclick={() => picks && !checked && follow(row)}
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
			<li class={{ selected: filled(k) }}>
				{#if checked}
					<label class="tick">
						{#if canCheck?.(row) ?? true}<input type="checkbox" checked={checked.includes(k)} aria-label="Pick {cols[0].text(row)}" onchange={() => toggle(row)} />{/if}
					</label>
				{/if}
				<svelte:element
					this={href && !checked ? 'a' : 'div'}
					class="hit"
					role={href && !checked ? undefined : 'presentation'}
					href={href && !checked ? to(href(row)) : undefined}
					aria-current={!checked && filled(k) ? 'true' : undefined}
					onclick={(ev: MouseEvent) => (picks || checked) && clickRow(ev, row)}
				>
					<span class="body">
						<span class="title">{cols[0].text(row)}</span>
						<span class="meta facts">
							{#each cols.slice(1) as col (col.label)}
								{const text = $derived(inList(col, row))}
								{#if text}
									{#if col.status}<Status {text} as={col.tone?.(row)} />{:else}<span class={{ mono: col.mono }}>{text}</span>{/if}
								{/if}
							{/each}
						</span>
					</span>
				</svelte:element>
			</li>
		{/each}
	</ul>
{/if}

<style>
	/* The picked row's fill goes past the text on both sides, and the lines do not. */
	.wrap {
		margin-inline: -14px;
		padding-inline: 14px;
		overflow-x: auto;
	}
	table {
		width: 100%;
		border-collapse: separate;
		border-spacing: 0;
		table-layout: fixed;
	}
	th,
	td {
		height: 44px;
		padding: 0 14px 0 0;
		border-top: 1px solid var(--line);
		font-weight: 400;
		text-align: left;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	tbody tr:first-child > * {
		border-top: 0;
	}
	tbody th {
		font-weight: 500;
	}
	th:last-child,
	td:last-child {
		padding-right: 0;
	}
	td {
		color: var(--sec);
	}
	thead th {
		height: 32px;
		border: 0;
		font-size: 13px;
		color: var(--sec);
	}
	thead button {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		padding: 0;
		border: 0;
		background: none;
		font-weight: 400;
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
		opacity: 0.5;
	}
	.go {
		cursor: default;
	}
	tr:focus-visible {
		outline-offset: -3px;
		border-radius: 10px;
	}
	@media (hover: hover) {
		tbody tr.go:not(.selected):hover a {
			text-decoration: underline;
			text-underline-offset: 3px;
		}
	}
	tr.selected > * {
		background: var(--fill);
	}
	tr.selected > *,
	tr.selected + tr > * {
		border-top-color: transparent;
	}
	tr.selected > :first-child {
		border-radius: 12px 0 0 12px;
		box-shadow: -14px 0 0 var(--fill);
	}
	tr.selected > :last-child {
		border-radius: 0 12px 12px 0;
		box-shadow: 14px 0 0 var(--fill);
	}
	th.check,
	td.check {
		width: 34px;
		padding-right: 0;
		text-overflow: clip;
	}
	input {
		width: 16px;
		height: 16px;
		margin: 0;
		accent-color: var(--ink);
		vertical-align: middle;
	}

	ul {
		margin-right: calc(-1 * var(--out, var(--bleed)));
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		align-items: stretch;
	}
	li + li {
		border-top: 1px solid var(--line);
	}
	li.selected {
		position: relative;
		isolation: isolate;
	}
	li.selected::before {
		content: '';
		position: absolute;
		z-index: -1;
		inset: 0 max(4px, var(--bleed) - 14px) 0 -14px;
		border-radius: 18px;
		background: var(--fill);
	}
	li.selected,
	li.selected + li {
		border-top-color: transparent;
	}
	.tick {
		display: flex;
		align-items: center;
		width: 44px;
	}
	.tick input {
		width: 24px;
		height: 24px;
	}
	.hit {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 14px;
		padding: 12px var(--bleed) 12px 0;
		text-decoration: none;
	}
	a.hit:active .title {
		opacity: 0.6;
	}
	.body {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 1px;
	}
	.title {
		line-height: 22px;
		font-weight: 500;
		overflow-wrap: anywhere;
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 3;
		line-clamp: 3;
		overflow: hidden;
	}
	.meta {
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
		overflow-wrap: anywhere;
	}
</style>
