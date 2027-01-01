<script lang="ts">
	import { post } from '#lib/api.ts';
	import { ago, exact } from '#lib/format.ts';
	import { Empty, Row, Section, Status } from '#lib/ui/index.ts';
	import ItemSheet from './ItemSheet.svelte';
	import Remove from './Remove.svelte';

	let { project, list, reload }: { project: string; list: { name: string; changedAt?: string }[]; reload: () => Promise<unknown> } = $props();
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
	const value = { key: 'value', label: 'Value', secret: true, rows: 3 };
</script>

<p class="sec small">Agents and checks in this project can read these. Use test accounts and test databases only, never production. Deploys have their own secrets.</p>
<Section title="Secrets" foot="Each one is an environment variable in sessions that change code and in the project’s checks. Questions, investigations, reviews, and pull requests from forks don’t get them. A value is hidden in replies, logs, and history, and nobody can see it here again.">
	{#snippet actions()}
		<ItemSheet
			label="Add secret"
			title="Add a secret"
			action="project-secret"
			extra={{ project }}
			asks={[
				{ key: 'key', label: 'Name', mono: true, placeholder: 'TEST_DB_URL' },
				{ ...value, help: 'At least 8 characters. Paste a key with several lines as it is.' }
			]}
			saved={reload}
		/>
	{/snippet}
	{#each list as s (s.name)}
		<Row title={s.name} mono sub={host.includes(s.name) ? 'On Grok, the value in this server’s shell settings is used and not this one. Remove it there, for example from ~/.zshrc.' : undefined}>
			{#snippet meta()}
				{#if host.includes(s.name)}<Status text="Also set on the server" as="warning" />{/if}
				{#if s.changedAt}<span title={exact(s.changedAt)}>Changed {ago(s.changedAt)}</span>{/if}
			{/snippet}
			{#snippet end()}
				<ItemSheet icon="pencil" label="Replace {s.name}" title="Replace {s.name}" ok="Save" action="project-secret" extra={{ project, key: s.name }} asks={[{ ...value, label: 'New value' }]} saved={reload} />
				<Remove what={s.name} action="project-secret-remove" body={{ project, key: s.name }} message="Tests that need it will fail or be skipped." saved={reload} />
			{/snippet}
		</Row>
	{:else}
		<Empty title="No secrets" text="Add what the tests need, such as the address of a test database." />
	{/each}
</Section>
