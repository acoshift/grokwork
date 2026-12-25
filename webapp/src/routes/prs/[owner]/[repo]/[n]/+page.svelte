<script lang="ts">
	import { page } from '$app/state';
	import { Page } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import PRView from '#lib/views/PRView.svelte';
	const p = $derived(page.params as { owner: string; repo: string; n: string });
	let project = $state('');
	const back = $derived(/\/ship$|\/reviews$|^\/today$|^\/sessions\//.test(shell.previous) ? shell.previous : project ? `/projects/${encodeURIComponent(project)}/ship` : '/ship');
</script>

<Page title="#{p.n}" subtitle="{p.owner}/{p.repo}" inline {back}>
	{#key `${p.owner}/${p.repo}/${p.n}`}<PRView {...p} onload={(pr) => (project = pr.project ?? '')} />{/key}
</Page>
