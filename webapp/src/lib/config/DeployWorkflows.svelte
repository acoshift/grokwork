<script lang="ts">
	import { post } from '#lib/api.ts';
	import { Row, Section } from '#lib/ui/index.ts';
	import type { DeployWorkflow } from '#lib/types.ts';
	import { deployName, deployState } from '#lib/views/actions.ts';
	import type { Ask } from './AskSheet.svelte';
	import ItemSheet from './ItemSheet.svelte';
	import Remove from './Remove.svelte';

	// The GitHub Actions workflows that the error watch takes for deploys.
	let { project, list, on, repos, reload }: { project: string; list: DeployWorkflow[]; on: boolean; repos: string[]; reload: () => Promise<unknown> } = $props();
	let files = $state.raw<{ workflows: { repo: string; workflow: string; name?: string }[]; incomplete?: boolean }>();
	// It asks GitHub, so it comes later and may be missing.
	$effect(() => {
		let gone = false;
		post<NonNullable<typeof files>>('/config/project-errors-watch-workflows', { project }).then(
			(r) => gone || (files = r),
			() => {}
		);
		return () => (gone = true);
	});
	const which = $derived.by((): Ask => {
		const found = files?.workflows ?? [];
		if (!found.length) return { key: 'workflow', label: 'Workflow file', mono: true, placeholder: `${repos[0] ?? 'owner/name'}/deploy.yml`, help: 'The repository, then the name of the file in .github/workflows.' };
		return {
			key: 'workflow',
			label: 'Workflow',
			options: [
				{ value: '', label: 'Choose a workflow' },
				...found.map((w) => ({ value: `${w.repo}/${w.workflow}`, label: `${repos.length > 1 ? w.repo.split('/')[1] + '/' : ''}${w.workflow}${w.name ? ` (${w.name.slice(0, 60)})` : ''}` }))
			]
		};
	});
	const limits = (d?: DeployWorkflow): Ask[] => [
		{ key: 'branches', label: 'Branches or tags, one per line', lines: true, mono: true, optional: true, value: d?.branches?.join('\n'), help: 'Empty takes only the main branch. v* takes all that start with v, and * takes any.' },
		{ key: 'title', label: 'Only runs with this in their title', optional: true, value: d?.title, help: 'For a workflow that is started by hand and told where to deploy. Its run-name has to say it, such as “Deploy to production”.' }
	];
</script>

<Section title="Deploys with GitHub Actions" foot="A good run of one of these counts as a deploy. Grok Work looks for new errors more often after it, and a new error shows the run and the pull requests that were new in it. Deploys of Grok Work itself count without this.">
	{#snippet actions()}
		<ItemSheet
			label="Add workflow"
			title="Add a workflow that deploys"
			note={files?.incomplete && files.workflows.length ? 'GitHub did not list the workflows of every repository.' : undefined}
			action="project-errors-watch-workflow"
			extra={{ project }}
			asks={[which, { key: 'env', label: 'Environment', placeholder: 'production', help: 'Your name for it. Add a workflow once for each environment that it deploys to.' }, ...limits()]}
			saved={reload}
		/>
	{/snippet}
	{#each list as d (`${d.repo}/${d.workflow} ${d.env}`)}
		{const s = $derived(deployState(d, on))}
		{const same = $derived({ project, repo: d.repo, workflow: d.workflow, env: d.env })}
		<Row title={deployName(d)} status={s.status} tone={s.tone} sub={s.text}>
			{#snippet meta()}<span>{d.repo}</span><span>{d.branches?.length ? d.branches.join(', ') : 'main branch'}</span>{#if d.title}<span>“{d.title}” in the title</span>{/if}{/snippet}
			{#snippet end()}
				<ItemSheet icon="pencil" label="Change {deployName(d)}" title={deployName(d)} ok="Save" action="project-errors-watch-workflow" extra={same} asks={limits(d)} saved={reload} />
				<Remove what={deployName(d)} action="project-errors-watch-workflow-remove" body={same} saved={reload} />
			{/snippet}
		</Row>
	{:else}<Row sub="None, so only deploys by Grok Work are known." />{/each}
</Section>
