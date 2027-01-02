<script lang="ts">
	import { post } from '#lib/api.ts';
	import { ago, exact } from '#lib/format.ts';
	import { Empty, Row, Section, Status } from '#lib/ui/index.ts';
	import ItemSheet from './ItemSheet.svelte';
	import Remove from './Remove.svelte';

	let { project, list, reload }: { project: string; list: { name: string; changedAt?: string; changedBy?: string }[]; reload: () => Promise<unknown> } = $props();
	// Starts a shell on the server, so it comes after the list and may be missing.
	let host = $state<string[]>([]);
	const names = $derived(list.map((s) => s.name).join(' '));
	$effect(() => {
		if (!names) return void (host = []);
		let gone = false;
		post<{ names: string[] }>('/config/project-secrets-host', { project }).then(
			(r) => gone || (host = r.names ?? []),
			() => {}
		);
		return () => (gone = true);
	});
</script>

<p class="sec">Agents that change code can read these. Use values for tests only, never for production.</p>
<Section foot="Each one is an environment variable in sessions that change code and in the project’s checks. Questions, investigations, reviews, and pull requests from forks don’t get them. A value is hidden in replies, logs, and history, and nobody can see it here again. Deploys have their own secrets.">
	{#each list as s (s.name)}
		<Row title={s.name} mono sub={host.includes(s.name) ? 'On Grok, the value in this server’s shell settings is used and not this one. Remove it there, for example from ~/.zshrc.' : undefined}>
			{#snippet meta()}
				{#if host.includes(s.name)}<Status text="Also set on the server" as="warning" />{/if}
				{#if s.changedAt}<span title={exact(s.changedAt)}>Changed {ago(s.changedAt, true)}{s.changedBy ? ` by ${s.changedBy}` : ''}</span>{/if}
			{/snippet}
			{#snippet end()}
				<ItemSheet label="Replace" title="Replace {s.name}" ok="Save" action="project-secret" extra={{ project, key: s.name }} asks={[{ key: 'value', label: 'New value', secret: true, rows: 3 }]} saved={reload} />
				<Remove what={s.name} action="project-secret-remove" body={{ project, key: s.name }} message="Tests that need it will fail or be skipped." saved={reload} />
			{/snippet}
		</Row>
	{:else}
		<Empty title="No secrets" text="Add what the tests need, such as the address of a test database." />
	{/each}
</Section>
