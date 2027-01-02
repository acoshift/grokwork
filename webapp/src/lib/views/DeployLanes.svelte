<script lang="ts">
	import type { Snippet } from 'svelte';
	import { path } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { label } from '#lib/format.ts';
	import type { DeployLane } from '#lib/types.ts';
	import { Row, Section, Status } from '#lib/ui/index.ts';
	import { envOrder, laneId, laneRun, laneState } from './deploys.ts';
	// What is live, by service and environment: a table on the Mac, and a list for each
	// service elsewhere.
	interface Props {
		lanes: DeployLane[];
		/** Services and environments that can have no deploy yet. */
		services?: string[];
		envs?: string[];
		selected?: string;
		onselect: (lane: string) => void;
		/** Buttons for one service. */
		tools?: Snippet<[string]>;
		/** Why a service cannot go to an environment. */
		why?: (service: string, env: string) => string | undefined;
	}
	let { lanes, services = [], envs = [], selected, onselect, tools, why }: Props = $props();
	const columns = $derived(envOrder([...envs, ...lanes.map((l) => l.env)]));
	const names = $derived([...new Set([...services, ...lanes.map((l) => l.service ?? '')])].sort());
	const at = (service: string, env: string) => lanes.find((l) => (l.service ?? '') === service && (l.env ?? '') === env);
	const href = (l: DeployLane) => path('projects', l.project, 'deploys', laneRun(l));
	const title = (service: string) => service || lanes[0]?.project || 'Service';
	function pick(ev: MouseEvent, l: DeployLane) {
		if (device.phone || ev.button || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
		ev.preventDefault();
		onselect(laneId(l));
	}
</script>

{#if device.mac}
	<div class="wrap">
		<table style:min-width="{180 + columns.length * 170}px">
			<thead>
				<tr><th scope="col" class="first">Service</th>{#each columns as e (e)}<th scope="col">{label(e) || 'Deploy'}</th>{/each}{#if tools}<th scope="col" class="tools"><span class="sr">Actions</span></th>{/if}</tr>
			</thead>
			<tbody>
				{#each names as s (s)}
					<tr>
						<th scope="row">{title(s)}</th>
						{#each columns as e (e)}
							{const l = $derived(at(s, e))}
							{const state = $derived(l && laneState(l))}
							<td class={{ on: l && selected === laneId(l) }}>
								{#if l && state}<a class="facts" href={href(l)} onclick={(ev) => pick(ev, l)} title={l.subject} aria-current={selected === laneId(l) ? 'true' : undefined}><Status text={state.text} as={state.tone} /><span>{state.rest}</span></a>
								{:else}<span title={why?.(s, e)}>{why?.(s, e) || 'Nothing'}</span>{/if}
							</td>
						{/each}
						{#if tools}<td class="tools">{@render tools(s)}</td>{/if}
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{:else}
	{#each names as s (s)}
		{#snippet buttons()}{@render tools?.(s)}{/snippet}
		<Section title={title(s)} actions={tools ? buttons : undefined}>
			{#each columns as e (e)}
				{const l = $derived(at(s, e))}
				{const state = $derived(l && laneState(l))}
				{#if l && state}
					{#if device.phone}<Row title={label(e) || 'Deploy'} status={state.text} tone={state.tone} sub={state.rest} href={href(l)} />
					{:else}<Row title={label(e) || 'Deploy'} status={state.text} tone={state.tone} sub={state.rest} selected={selected === laneId(l)} onclick={() => onselect(laneId(l))} />{/if}
				{:else if services.includes(s)}<Row title={label(e) || 'Deploy'} sub={why?.(s, e) || 'Nothing deployed yet'} />{/if}
			{/each}
		</Section>
	{/each}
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
	}
	th,
	td {
		height: 44px;
		padding: 0 14px 0 0;
		border-top: 1px solid var(--line);
		font-weight: 400;
		text-align: left;
		color: var(--sec);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	tbody tr:first-child > * {
		border-top: 0;
	}
	thead th {
		height: 32px;
		border: 0;
		font-size: 13px;
	}
	tbody th {
		font-weight: 500;
		color: var(--ink);
	}
	.first {
		width: 19%;
	}
	.tools {
		width: 170px;
		padding: 0;
		text-align: right;
	}
	td a {
		text-decoration: none;
	}
	/* The fill begins before the text, in the empty end of the cell on its left. */
	.on {
		border-radius: 12px;
		background: var(--fill);
		box-shadow: -12px 0 0 var(--fill);
	}
	@media (hover: hover) {
		td a:hover {
			text-decoration: underline;
			text-underline-offset: 3px;
		}
	}
</style>
