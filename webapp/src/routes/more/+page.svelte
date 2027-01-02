<script lang="ts">
	import { me } from '#lib/me.svelte.ts';
	import { to } from '#lib/nav.ts';
	import { Page, Row, Section } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
</script>

<Page title="More">
	<Section title="Work">
		<Row icon="play" title="Running" trail={shell.running ? String(shell.running) : undefined} href={to('/running')} />
		<Row icon="sessions" title="Sessions" href={to('/sessions')} />
		<Row icon="cases" title="Cases" href={to('/cases')} />
		<Row icon="ship" title="Ship" href={to('/ship')} />
		<Row icon="reviews" title="Reviews" href={to('/reviews')} />
	</Section>
	<Section title="Activity">
		<Row icon="deploys" title="Deploys" href={to('/deploys')} />
		<Row icon="spend" title="Spend" href={to('/spend')} />
		<Row icon="history" title="Weekly summary" href={to('/weekly')} />
		<Row icon="worktrees" title="Worktrees" href={to('/worktrees')} />
	</Section>
	<Section>
		<Row icon="account" title="Account" sub={me.who?.displayName} href={to('/account')} />
		{#if me.isAdmin}
			<Row icon="config" title="Config" href={to('/config')} />
			<Row icon="list" title="Audit log" href={to('/audit')} />
		{/if}
	</Section>
</Page>
