<script lang="ts">
	import { post } from '#lib/api.ts';
	import { ago } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { AccountPage, AccountSettings } from '#lib/types.ts';
	import { Btn, Field, FormSheet, KV, Page, Row, Section, State, Status, Toggle } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import PushSettings from '#lib/views/PushSettings.svelte';
	import LoginTokens from '#lib/views/LoginTokens.svelte';
	import { device } from '#lib/device.svelte.ts';

	const account = new Resource<AccountPage>(() => '/account');
	const settings = new Resource<AccountSettings>(() => '/account/settings');
	let sheet = $state(false);
	let key = $state('');

	// Linking goes through the provider's site and comes back here with the result,
	// so these are real form posts that leave the page.
	async function submit(action: string, name: string, value: string) {
		// Signing in again in another tab replaces the token this page holds.
		await me.load();
		if (me.error) throw new Error(me.error);
		const form = document.createElement('form');
		form.method = 'POST';
		form.action = action;
		for (const [k, v] of Object.entries({ csrf: me.who?.csrf ?? '', [name]: value })) {
			const input = document.createElement('input');
			input.type = 'hidden';
			input.name = k;
			input.value = v;
			form.append(input);
		}
		document.body.append(form);
		form.submit();
	}
	const result = $derived(param('err') || param('ok'));
</script>

<Page title="Account" subtitle={me.who?.displayName} back={device.phone ? '/more' : undefined}>
	<div class="col">
		{#if result}
			<div class={['result', { bad: param('err') }]} role="status">
				<span>{result}</span>
				<Btn plain icon="close" label="Dismiss" onclick={async () => { await setParam('ok', undefined); await setParam('err', undefined); }} />
			</div>
		{/if}
		<State of={account}>
			{#snippet children(a)}
				<Section title="You">
					<KV label="Name" value={a.displayName} />
					<KV label="Role" value={a.role} />
					<KV label="Account ID" value={a.actorId} mono />
				</Section>
				<Section title="Logins" foot="GitHub is how commits and pull requests get your name.">
					{#each a.logins ?? [] as l (l.actorId)}
						<Row title={l.label || l.provider} sub={[l.name, l.subject, l.canonical ? 'this account' : l.linkedAt ? `linked ${l.linkedAt}` : ''].filter(Boolean).join(', ')}>
							{#snippet end()}
								{#if l.handleUnverified}<Status text="sign in with GitHub again to confirm the name" as="warning" />{/if}
								{#if !l.canonical && a.linkingAvailable}
									<Btn
										plain
										icon="trash"
										label={`Unlink ${l.label || l.provider}`}
										confirm={{ title: `Unlink your ${l.label || l.provider} login?`, message: 'You are signed out everywhere and sign in again. Access that moved to this account when you linked it stays here.', ok: 'Unlink', danger: true }}
										onclick={() => submit('/account/unlink', 'alias', l.actorId ?? '')}
									/>
								{/if}
							{/snippet}
						</Row>
					{/each}
					{#each a.linkOptions ?? [] as o (o.key)}
						<Row title={`Link ${o.label}`}>
							{#snippet end()}
								<Btn
									confirm={{ title: `Link your ${o.label} login?`, message: `You sign in at ${o.label} to prove it is yours. Its project access, teams, sessions, and cases move to this account and don’t move back.`, ok: 'Continue' }}
									onclick={() => submit('/account/link', 'provider', o.key)}>Link…</Btn
								>
							{/snippet}
						</Row>
					{/each}
				</Section>
			{/snippet}
		</State>
		{#if me.who?.authEnabled}<PushSettings /><LoginTokens />{/if}
		{#if settings.data?.messages && me.who?.authEnabled}
			{const discord = $derived(settings.data.messages)}
			<Section title="Messages" foot={discord.canDiscord ? 'It names the sender and has a link, and never the subject or text.' : 'Your account has no Discord login, so there is nowhere to send it.'} padded>
				<Toggle label="Tell me on Discord about new messages" bind:checked={() => discord.discord && discord.canDiscord, (on) => void act(async () => (settings.data = await post('/account/settings/message-discord', { on })))} />
			</Section>
		{/if}
		{#if settings.data?.available}
			<Section title="Grok Build" foot={settings.data.wakeOn ? 'Used to tell your Grok Build agent that a session it waits for has finished.' : 'Not used: messages to Grok Build agents are turned off on this server, in grokBuildHook in config.json.'}>
				<Row title="Cursor API key" sub={settings.data.cursorKeySet ? `Stored ${ago(settings.data.cursorKeySavedAt)}` : 'Not set. Add one to get these messages.'}>
					{#snippet end()}
						<Btn onclick={() => ((key = ''), (sheet = true))}>{settings.data?.cursorKeySet ? 'Replace…' : 'Add…'}</Btn>
						{#if settings.data?.cursorKeySet}
							<Btn plain icon="trash" label="Remove the key" confirm={{ title: 'Remove your Cursor API key?', message: 'Your Grok Build agents get no more messages from grokwork until you add another.', ok: 'Remove', danger: true }} onclick={async () => { await post('/account/settings/cursor-key/clear'); await settings.reload(); }} />
						{/if}
					{/snippet}
				</Row>
			</Section>
		{:else if settings.data && me.who?.authEnabled}
			<Section title="Grok Build"><Row sub="These settings are not available: the saved ones could not be read. The server’s log has the reason." /></Section>
		{/if}
		{#if me.who?.authEnabled}<form method="POST" action="/logout" data-sveltekit-reload><Btn type="submit">Sign out</Btn></form>{/if}
	</div>
</Page>

<FormSheet title="Cursor API key" ok="Save" done="Key saved." disabled={!key.trim()} bind:open={sheet} submit={async () => { await post('/account/settings/cursor-key', { key: key.trim() }); key = ''; await settings.reload(); }}>
	<Field label="Key" type="password" bind:value={key} autofocus />
</FormSheet>

<style>
	.col {
		display: flex;
		flex-direction: column;
		gap: 24px;
		width: 100%;
		max-width: 640px;
	}
	.result {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 8px 8px 8px 16px;
		border-radius: 12px;
		background: var(--fill);
		overflow-wrap: anywhere;
	}
	.bad {
		color: var(--red);
	}
</style>
