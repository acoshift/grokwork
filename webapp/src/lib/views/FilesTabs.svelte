<script lang="ts">
	import { path } from '#lib/api.ts';
	import { open } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ProjectOverview } from '#lib/types.ts';
	import { Segmented } from '#lib/ui/index.ts';
	// The two places for files, in a project that has both.
	let { project, now }: { project: string; now: 'folder' | 'files' } = $props();
	const overview = new Resource<ProjectOverview>(() => path('projects', project));
</script>

{#if overview.data?.folderEnabled && overview.data.storageEnabled}
	<Segmented label="Place" options={[{ value: 'folder', label: 'Project folder' }, { value: 'files', label: 'Storage' }]} value={now} onpick={(v) => v !== now && void open(path('projects', project, v))} />
{/if}
