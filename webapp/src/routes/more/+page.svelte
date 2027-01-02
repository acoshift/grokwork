<script lang="ts">
	import { me } from '#lib/me.svelte.ts';
	import { to } from '#lib/nav.ts';
	import { Page, Row, Section } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	const count = (n = 0) => (n ? String(n) : undefined);
</script>

<Page title="More">
	<Section title="Work">
		<Row title="Running" trail={count(shell.running)} href={to('/running')} />
		<Row title="Sessions" href={to('/sessions')} />
		<Row title="Cases" trail={count(shell.counts?.data?.casesOpen)} href={to('/cases')} />
		<Row title="Ship" trail={count(shell.openPRs)} href={to('/ship')} />
		<Row title="Reviews" trail={count(shell.counts?.data?.reviewsWaiting)} href={to('/reviews')} />
	</Section>
	<Section title="Reports">
		<Row title="Deploys" href={to('/deploys')} />
		<Row title="Weekly summary" href={to('/weekly')} />
		<Row title="Spend" href={to('/spend')} />
		<Row title="Worktrees" href={to('/worktrees')} />
		{#if me.isAdmin}<Row title="Audit log" href={to('/audit')} />{/if}
	</Section>
	<Section title="You and this server">
		<Row title={me.who?.displayName || 'Account'} sub="Account, logins, notifications" href={to('/account')} />
		{#if me.isAdmin}<Row title="Settings" sub="For all projects" href={to('/config')} />{/if}
	</Section>
</Page>
