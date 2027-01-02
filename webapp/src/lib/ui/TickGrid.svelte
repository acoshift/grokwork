<script lang="ts">
	import Icon from './Icon.svelte';
	// Rows with the same few choices, each on or off: the efforts of each model. A cell
	// that is undefined has no such choice.
	interface Line {
		key: string;
		label: string;
		sub?: string;
		cells: (boolean | undefined)[];
	}
	interface Props {
		label: string;
		cols: string[];
		rows: Line[];
		ontoggle?: (key: string, col: number, on: boolean) => void;
		/** Keeps one cell from being changed while it is saved. */
		busy?: string;
	}
	let { label, cols, rows, ontoggle, busy }: Props = $props();
</script>

<table aria-label={label}>
	<thead><tr><th><span class="sr">Name</span></th>{#each cols as c (c)}<th scope="col">{c}</th>{/each}</tr></thead>
	<tbody>
		{#each rows as r (r.key)}
			<tr>
				<th scope="row">{r.label}{#if r.sub}<span class="sub">{r.sub}</span>{/if}</th>
				{#each cols as c, i (c)}
					<td>
						{#if r.cells[i] !== undefined}
							<button type="button" role="checkbox" aria-checked={r.cells[i]} aria-label="{r.label} {c}" disabled={!ontoggle || busy === r.key} onclick={() => ontoggle?.(r.key, i, !r.cells[i])}>
								<span class={{ on: r.cells[i] }}>{#if r.cells[i]}<Icon name="check" size={15} weight={2.6} />{/if}</span>
							</button>
						{/if}
					</td>
				{/each}
			</tr>
		{/each}
	</tbody>
</table>

<style>
	table {
		width: 100%;
		border-collapse: collapse;
	}
	th {
		padding: 8px 0;
		font-weight: 500;
		text-align: left;
		line-height: 20px;
	}
	thead th {
		padding: 4px 0;
		font-size: 13px;
		font-weight: 400;
		text-align: center;
		color: var(--sec);
	}
	tbody tr + tr {
		border-top: 1px solid var(--line);
	}
	td,
	thead th:not(:first-child) {
		width: 46px;
		padding: 0;
	}
	.sub {
		display: block;
		font-size: 13px;
		line-height: 17px;
		font-weight: 400;
		color: var(--sec);
	}
	button {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 46px;
		height: 46px;
		padding: 0;
		border: 0;
		background: none;
	}
	button span {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 24px;
		height: 24px;
		border-radius: 50%;
		box-shadow: inset 0 0 0 1.5px var(--off);
	}
	button .on {
		background: var(--ink);
		box-shadow: none;
		color: var(--inv);
	}
	:global([data-ui='mac']) :is(button, td, thead th:not(:first-child)) {
		width: 40px;
	}
	:global([data-ui='mac']) button {
		height: 36px;
	}
</style>
