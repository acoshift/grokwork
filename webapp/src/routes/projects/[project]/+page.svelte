<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { plural } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { projectNav } from '#lib/projects.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ProjectOverview } from '#lib/types.ts';
	import { Act, Page, Row, Section, State, Status } from '#lib/ui/index.ts';
	import SessionRows from '#lib/views/SessionRows.svelte';
	import Tiles from '#lib/views/Tiles.svelte';

	const project = $derived(page.params.project!);
	const base = $derived(path('projects', project));
	const overview = new Resource<ProjectOverview>(() => base, { live: ['dashboard', 'ship', 'cases', 'history', 'config'] });
</script>

<Page title={project} back={device.phone ? '/' : undefined}>
	{#snippet actions()}
		{#if me.canCase(project)}<Act icon="cases" label="New case" href={to(base + '/cases/new')} />{/if}
		{#if me.canStart(project)}<Act icon="plus" label="New session" primary href={to(base + '/start')} />{/if}
	{/snippet}
	<State of={overview}>
		{#snippet children(o)}
			{#if device.phone}
				<Section>
					{#each projectNav(project, o).slice(1) as n (n.suffix)}<Row icon={n.icon} title={n.label} href={to(base + n.suffix)} />{/each}
				</Section>
			{/if}
			<Tiles
				tiles={[
					{ label: 'Running', value: o.running ?? 0, href: `${base}/sessions?state=running` },
					{ label: o.engineering ? `Open cases, ${o.engineering} with engineering` : 'Open cases', value: o.casesOpen ?? 0, href: base + '/cases' },
					{ label: o.draft ? `Open PRs, ${plural(o.draft, 'draft')}` : 'Open PRs', value: o.openPRs ?? 0, href: base + '/ship' },
					{ label: 'CI failing', value: o.checksFailing ?? 0, bad: !!o.checksFailing, href: `${base}/ship?state=failing` }
				]}
			/>
			{#if o.runs?.length}
				<Section title="Running now">
					{#each o.runs as r (r.sessionId)}
						<Row href={to(sessionPath(r.sessionId), { project })} title={r.activity || 'Working'} trail={r.elapsed}>
							{#snippet meta()}<Status text="running" />{#if r.queueLen}<span>{r.queueLen} queued</span>{/if}{/snippet}
						</Row>
					{/each}
				</Section>
			{/if}
			<Section title="Recent sessions">
				{#if o.recent?.length}<SessionRows sessions={o.recent} {project} />{:else}<Row sub="Nobody has started a session here yet." />{/if}
			</Section>
		{/snippet}
	</State>
</Page>
