<script lang="ts">
	import { push } from '#lib/push.svelte.ts';
	import { to } from '#lib/nav.ts';
	import { Btn, Row, Section } from '#lib/ui/index.ts';

	// Only where the person can do something about it.
	if (!push.later) void push.load();
	const show = $derived(!push.later && (push.state === 'off' || push.state === 'install'));
</script>

{#if show}
	<Section>
		<Row icon="bell" title={push.stopped ? `Notifications stopped on ${push.here}` : `Get these on ${push.here}`} sub={push.state === 'install' ? 'Notifications work once Grok Work is on your Home Screen.' : 'A notification when something new comes in.'}>
			{#snippet end()}
				{#if push.state === 'install'}<Btn href={to('/account')}>Show how</Btn>
				{:else}<Btn primary done="Notifications are on." onclick={push.turnOn}>Turn on</Btn>{/if}
				<Btn plain icon="close" label="Not now" onclick={push.notNow} />
			{/snippet}
		</Row>
	</Section>
{/if}
