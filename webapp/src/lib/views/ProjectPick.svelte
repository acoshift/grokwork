<script lang="ts">
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Pop } from '#lib/ui/index.ts';
	// Narrows a page about every project to one, as ?project=name.
</script>

{#if (me.who?.projects.length ?? 0) > 1}
	<Pop label="Project" value={param('project')} options={[{ value: '', label: 'All projects' }, ...(me.who?.projects ?? [])]} onpick={(v) => setParam('project', v)} />
{/if}
