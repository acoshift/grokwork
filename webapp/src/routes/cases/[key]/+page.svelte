<script lang="ts">
	import { page } from '$app/state';
	import { device } from '#lib/device.svelte.ts';
	import { Page } from '#lib/ui/index.ts';
	import CaseView from '#lib/views/CaseView.svelte';
	import { shell } from '#lib/ui/shell.svelte.ts';
	const key = $derived(page.params.key!);
	let project = $state('');
	const back = $derived(shell.previous.endsWith('/cases') || shell.previous === '/today' ? shell.previous : project && !device.phone ? `/projects/${project}/cases` : '/cases');
</script>

<Page title={key} subtitle={project} inline {back}>
	{#key key}<CaseView id={key} onload={(c) => (project = c.project ?? '')} />{/key}
</Page>
