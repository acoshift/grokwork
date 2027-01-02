<script lang="ts">
	import { page } from '$app/state';
	import { path, withQuery } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { to } from '#lib/nav.ts';
	import { projectNav, type ProjectPage } from '#lib/projects.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { shipWork } from '#lib/slashes.ts';
	import type { ProjectOverview, ShipBoard, ShipRow } from '#lib/types.ts';
	import { Act, Icon, Page, Row, Section, State } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import RunRows from '#lib/views/RunRows.svelte';
	import SessionRows from '#lib/views/SessionRows.svelte';
	import ShipRows from '#lib/views/ShipRows.svelte';

	const project = $derived(page.params.project!);
	const base = $derived(path('projects', project));
	const overview = new Resource<ProjectOverview>(() => base, { live: ['dashboard', 'ship', 'cases', 'history', 'config'] });
	const ship = new Resource<ShipBoard>(() => withQuery('/ship', { project, state: 'open' }), { live: ['ship', 'dashboard'] });
	// What a person has to do something about, what is in the way first.
	const MAX = 8;
	const ORDER = ['bad', 'warning', 'good'];
	const at = (r: ShipRow) => ORDER.indexOf(shipWork(r).tone);
	const needs = $derived((ship.data?.rows ?? []).filter((r) => !r.old && at(r) >= 0).toSorted((a, b) => at(a) - at(b)));
	function says(o: ProjectOverview) {
		const failed = o.checksFailing ? `, ${o.checksFailing} with failed checks` : '';
		return o.openPRs ? plural(o.openPRs, 'open pull request') + failed : 'No open pull requests';
	}
	const runs = $derived((shell.projects?.data?.runs ?? []).filter((r) => r.project === project));
</script>

{#snippet menu(name: string, pages: ProjectPage[])}
	<section class="menu">
		<h2>{name}</h2>
		<ul>
			{#each pages as n (n.suffix)}<li><a href={to(base + n.suffix)}><span class="grow">{n.label}</span>{#if n.count}<span class="sec">{n.count}</span>{/if}</a></li>{/each}
		</ul>
	</section>
{/snippet}

<Page title={project} subtitle={overview.data ? says(overview.data) : undefined} back={device.phone ? '/' : undefined}>
	{#snippet actions()}
		{#if me.canCase(project)}<Act icon="cases" label="New case" href={to(base + '/cases/new')} />{/if}
		{#if me.canStart(project)}<Act icon="plus" label="New session" primary href={to(base + '/start')} />{/if}
	{/snippet}
	<State of={overview}>
		{#snippet children(o)}
			{#if me.canAgent}<a class="agent" href={to(base + '/agent')}><Icon name="ask" size={device.mac ? 17 : 20} />Ask or tell the {project} agent</a>{/if}
			{#if runs.length}
				<Section title="Running now" count={runs.length}><RunRows {runs} /></Section>
			{/if}
			{#if needs.length}
				<Section title="Needs someone" count={needs.length} foot={needs.length > MAX ? `Showing ${MAX} of ${needs.length}. The rest is under Ship.` : undefined}><ShipRows rows={needs.slice(0, MAX)} /></Section>
			{/if}
			{#if !device.mac}
				{const pages = $derived(projectNav(project, o).filter((n) => n.suffix && n.suffix !== '/agent'))}
				{@render menu('Work', pages.filter((n) => !n.group))}
				{@render menu('Code', pages.filter((n) => n.group))}
			{/if}
			<Section title="Recent sessions">
				{#if o.recent?.length}<SessionRows sessions={o.recent} {project} />{:else}<Row sub="Nobody has started a session here yet." />{/if}
			</Section>
		{/snippet}
	</State>
</Page>

<style>
	.agent {
		display: flex;
		align-items: center;
		gap: 10px;
		min-height: 50px;
		margin-top: -8px;
		padding: 0 18px;
		border-radius: 25px;
		background: var(--fill);
		color: var(--sec);
		text-decoration: none;
	}
	h2 {
		font-size: 20px;
		line-height: 25px;
		font-weight: 700;
		letter-spacing: -0.01em;
	}
	ul {
		display: grid;
		grid-template-columns: 1fr 1fr;
		column-gap: 24px;
		padding: 0;
		list-style: none;
	}
	li a {
		display: flex;
		align-items: center;
		gap: 8px;
		min-height: 46px;
		border-bottom: 1px solid var(--line);
		text-decoration: none;
	}
	li a:active {
		opacity: 0.6;
	}
	:global([data-ui='pad']) ul {
		grid-template-columns: repeat(3, 1fr);
	}
	:global([data-ui='mac']) .agent {
		min-height: 40px;
		padding: 0 16px;
		border-radius: 20px;
	}
	@media (hover: hover) {
		.agent:hover {
			color: var(--ink);
		}
	}
</style>
