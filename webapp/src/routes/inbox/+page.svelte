<script lang="ts">
	import { post } from '#lib/api.ts';
	import { ago } from '#lib/format.ts';
	import { fromServer, isExternal, sessionPath, to } from '#lib/nav.ts';
	import type { InboxItem } from '#lib/types.ts';
	import { Btn, Empty, Page, Row, Section, State } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';

	const inbox = $derived(shell.inbox!);
	const href = (i: InboxItem) => fromServer(i.url) || (i.unitId ? to(sessionPath(i.unitId)) : undefined);
	async function read(body: Record<string, unknown>) {
		await post('/inbox/read', body);
		await inbox.reload();
	}
</script>

<Page title="Inbox">
	{#snippet actions()}
		{#if shell.unread}<Btn onclick={() => read({ all: true })}>Mark all read</Btn>{/if}
	{/snippet}
	<State of={inbox}>
		{#snippet children(data)}
			{#if data.items.length}
				<Section>
					{#each data.items as i (i.seq)}
						{const link = $derived(href(i))}
						<!-- Opening one reads it. The write must not hold up the navigation. -->
						<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
						<div class="row" onclickcapture={(ev) => i.unread && (ev.target as Element).closest('a') && void read({ seq: i.seq }).catch(() => {})}>
							<Row title={i.subject || i.kind} bold={i.unread} sub={i.body} href={link} external={!!link && isExternal(link)}>
								{#snippet meta()}{#if i.unread}<span class="dot"></span>Unread{/if}<span>{i.project}</span><span>{ago(i.at)}</span>{/snippet}
								{#snippet end()}{#if i.unread}<Btn plain icon="check" label="Mark read" onclick={() => read({ seq: i.seq })} />{/if}{/snippet}
							</Row>
						</div>
					{/each}
				</Section>
			{:else}
				<Empty icon="inbox" title="Inbox is empty" text="Runs you started or watch report here when they finish." />
			{/if}
		{/snippet}
	</State>
</Page>

<style>
	.row + .row {
		border-top: 0.5px solid var(--line);
	}
	.dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--blue);
	}
</style>
