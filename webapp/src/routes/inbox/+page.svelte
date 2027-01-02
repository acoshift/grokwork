<script lang="ts">
	import { post } from '#lib/api.ts';
	import { ago } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { fromServer, isExternal, param, sessionPath, setParams, to } from '#lib/nav.ts';
	import type { InboxItem } from '#lib/types.ts';
	import { Act, Btn, Empty, Page, Row, Section, Segmented, State, Status } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import Conversations from '#lib/views/Conversations.svelte';
	import { notice } from '#lib/views/notice.ts';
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
		{:else if shell.unreadNotices}<Act icon="check" label="Mark all as read" onclick={() => void act(() => read({ all: true }))} />{/if}
	{/snippet}
	{#if tab === 'messages'}<Conversations onnew={() => (writing = true)} />
	{:else}
		{#if me.who?.authEnabled}<PushOffer />{/if}
		<State of={inbox}>
			{#snippet children()}
				{#if shell.notices.length}
					<!-- Opening one reads it. The write must not hold up the navigation. -->
					<Section>
						{#each shell.notices as i (i.seq)}
							{const link = $derived(href(i))}
							{const n = $derived(notice(i))}
							<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
							<div class="row" onclickcapture={(ev) => i.unread && (ev.target as Element).closest('a') && void read({ seq: i.seq }).catch(() => {})}>
								<Row title={n.title} bold={i.unread} trail={ago(i.at, true)} href={link} external={!!link && isExternal(link)}>
									{#snippet meta()}<Status text={n.status} as={n.tone} /><span>{n.where}</span>{#if i.unread}<span class="sr">Unread</span>{/if}{/snippet}
									{#if n.text}<span class="text">{n.text}</span>{/if}
									{#snippet end()}{#if i.unread}<Btn plain icon="check" label="Mark as read" onclick={() => read({ seq: i.seq })} />{/if}{/snippet}
								</Row>
							</div>
						{/each}
					</Section>
				{:else}
					<Empty title="No notices" text="Runs you started or watch report here when they finish." />
				{/if}
			{/snippet}
		</State>
	{/if}
</Page>

{#snippet tabs()}
	<Segmented label="Show" value={tab} options={[{ value: 'notices', label: count('Notices', shell.unreadNotices) }, { value: 'messages', label: count('Messages', shell.unreadMessages) }]} onpick={(v) => setParams({ tab: v, box: undefined, q: undefined })} />
{/snippet}

<MessageForm bind:open={writing} />

<style>
	.row + .row {
		border-top: 1px solid var(--line);
	}
	.text {
		display: -webkit-box;
		overflow: hidden;
		line-clamp: 2;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
		overflow-wrap: anywhere;
	}
	:global([data-ui='mac']) .text {
		line-height: 18px;
	}
</style>
