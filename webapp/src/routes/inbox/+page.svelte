<script lang="ts">
	import { post } from '#lib/api.ts';
	import { ago } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { fromServer, isExternal, param, sessionPath, setParams, to } from '#lib/nav.ts';
	import type { InboxItem } from '#lib/types.ts';
	import { Act, Btn, Empty, Page, Row, Section, Segmented, State } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import Conversations from '#lib/views/Conversations.svelte';
	import PushOffer from '#lib/views/PushOffer.svelte';
	import MessageForm from '#lib/views/MessageForm.svelte';

	const inbox = $derived(shell.inbox!);
	const mail = $derived(!!me.who?.authEnabled);
	// It opens on the list that was open last.
	const tab = $derived(mail ? param('tab') || localStorage.getItem('inbox') || 'notices' : 'notices');
	$effect(() => localStorage.setItem('inbox', tab));
	const count = (name: string, n: number) => (n ? `${name} ${n}` : name);
	let writing = $state(false);
	const href = (i: InboxItem) => fromServer(i.url) || (i.unitId ? to(sessionPath(i.unitId)) : undefined);
	async function read(body: Record<string, unknown>) {
		await post('/inbox/read', body);
		await inbox.reload();
	}
</script>

<Page title="Inbox" controls={mail ? tabs : undefined}>
	{#snippet actions()}
		{#if tab === 'messages'}{#if me.isMember}<Act icon="plus" label="New message" onclick={() => (writing = true)} />{/if}
		{:else if shell.unreadNotices}<Btn onclick={() => read({ all: true })}>Mark all read</Btn>{/if}
	{/snippet}
	{#if tab === 'messages'}<Conversations onnew={() => (writing = true)} />
	{:else}
	{#if me.who?.authEnabled}<PushOffer />{/if}
	<State of={inbox}>
		{#snippet children()}
			{#if shell.notices.length}
				<Section>
					{#each shell.notices as i (i.seq)}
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
				<Empty icon="inbox" title="No notices" text="Runs you started or watch report here when they finish." />
			{/if}
		{/snippet}
	</State>
	{/if}
</Page>

{#snippet tabs()}
	<Segmented label="Show" value={tab} options={[{ value: 'messages', label: count('Messages', shell.unreadMessages) }, { value: 'notices', label: count('Notices', shell.unreadNotices) }]} onpick={(v) => setParams({ tab: v, box: undefined })} />
{/snippet}

<MessageForm bind:open={writing} />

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
