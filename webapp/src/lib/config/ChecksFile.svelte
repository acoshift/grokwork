<script lang="ts">
	import { path } from '#lib/api.ts';
	import { me } from '#lib/me.svelte.ts';
	import type { Resource } from '#lib/query.svelte.ts';
	import type { ChecksFiles } from '#lib/types.ts';
	import { Btn, FormSheet, Row, Section, State } from '#lib/ui/index.ts';
	import ModelField from '../views/ModelField.svelte';
	import { start } from '../views/start';

	// The checks file on the main branch of each repository.
	let { project, of }: { project: string; of: Resource<ChecksFiles> } = $props();
	let writing = $state(false);
	let repo = $state('');
	let model = $state('');
</script>

<State {of}>
	{#snippet children(d)}
		{#each d.repos as r (r.repo)}
			<Section title={d.repos.length > 1 ? `Checks in ${r.repo}` : 'Checks'} foot="From {d.file} on the main branch. Pull requests and sessions run the file that they have themselves.">
				{#snippet actions()}
					{#if me.canStartFix(project)}<Btn onclick={() => ((repo = r.repo), (writing = true))}>{r.found ? 'Improve…' : 'Write it…'}</Btn>{/if}
				{/snippet}
				{#if r.error}<Row title="The file cannot be used" sub={r.error} />
				{:else}
					{#each r.checks as c (c.name)}
						<Row title={c.name} sub={c.run.trim().split('\n').join(' · ')}>{#snippet meta()}<span>{c.paths?.length ? `when ${c.paths.join(', ')} changes` : 'always'}</span>{/snippet}</Row>
					{:else}<Row sub="This repository has no {d.file} yet, so nothing is checked." />{/each}
				{/if}
			</Section>
		{:else}<Section title="Checks"><Row sub="The project has no repository yet." /></Section>{/each}
	{/snippet}
</State>

<FormSheet title="Write the checks" ok="Start session" note="An agent reads the repository’s workflows{of.data && of.data.repos.length > 1 ? ` in ${repo}` : ''} and the commands on this page, writes {of.data?.file}, and tries each check. You review the change before it merges." bind:open={writing} submit={() => start(path('projects', project, 'checks-file'), { repo, ...(model ? { model } : {}) })}>
	<ModelField {project} bind:value={model} />
</FormSheet>
