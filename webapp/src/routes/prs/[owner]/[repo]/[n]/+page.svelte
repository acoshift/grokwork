<script lang="ts">
	import { page } from '$app/state';
	import { path } from '#lib/api.ts';
	import { Page } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import PRView from '#lib/views/PRView.svelte';
	const p = $derived(page.params as { owner: string; repo: string; n: string });
	let project = $state('');
	const at = $derived(path('prs', p.owner, p.repo, p.n));
	// Its own changes and questions are below it, and no way back.
	const from = $derived(shell.previous.startsWith(at + '/') ? '' : shell.previousURL);
	const back = $derived(from || (project ? path('projects', project, 'ship') : '/ship'));
</script>

<Page title="#{p.n}" subtitle="{p.owner}/{p.repo}" inline {back}>
	{#key `${p.owner}/${p.repo}/${p.n}`}<PRView {...p} onload={(pr) => (project = pr.project ?? '')} />{/key}
</Page>
