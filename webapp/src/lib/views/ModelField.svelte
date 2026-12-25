<script lang="ts">
	import { path } from '#lib/api.ts';
	import { me } from '#lib/me.svelte.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import { Field } from '#lib/ui/index.ts';

	interface Models {
		groups?: { agent: string; label: string; models: { value: string; label: string; limits?: string }[] }[];
		defaults?: Record<string, { label: string; limits?: string }>;
	}
	// Picking a model spends money, so only people who can ship are offered one.
	// The server drops the choice from anyone else.
	let { project, kind = 'task', value = $bindable('') }: { project: string; kind?: 'task' | 'review' | 'ask'; value?: string } = $props();
	const models = new Resource<Models>(() => (me.canShip(project) ? path('projects', project, 'models') : null));
	const groups = $derived(models.data?.groups ?? []);
	const std = $derived(models.data?.defaults?.[kind]);
	const limits = $derived(value ? groups.flatMap((g) => g.models).find((m) => m.value === value)?.limits : std?.limits);
</script>

{#if groups.length}
	<Field
		label="Model"
		bind:value
		help={limits}
		options={[{ value: '', label: `Default (${std?.label ?? 'project'})` }, ...groups.map((g) => ({ group: g.label, options: g.models }))]}
	/>
{/if}
