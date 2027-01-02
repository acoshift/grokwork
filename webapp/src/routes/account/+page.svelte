<script lang="ts">
	import { post } from '#lib/api.ts';
	import { ago } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { AccountPage, AccountSettings, WeeklySummary } from '#lib/types.ts';
	import { Avatar, Btn, Field, FormSheet, KV, Page, Row, Section, State, Toggle } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import PushSettings from '#lib/views/PushSettings.svelte';
	import LoginTokens from '#lib/views/LoginTokens.svelte';
	import { device } from '#lib/device.svelte.ts';

	const account = new Resource<AccountPage>(() => '/account');
	const settings = new Resource<AccountSettings>(() => '/account/settings');
	const weekly = new Resource<WeeklySummary>(() => (me.who?.authEnabled ? '/weekly' : null));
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

<Page title={me.who?.displayName || 'Account'} subtitle={me.who?.displayName ? account.data && `Web ${account.data.role}` : undefined} back={device.phone ? '/more' : undefined}>
	<div class="col">
		{#if result}
			<div class={['result', { bad: param('err') }]} role="status">
				<span>{result}</span>
				<Btn plain icon="close" label="Dismiss" onclick={async () => { await setParam('ok', undefined); await setParam('err', undefined); }} />
			</div>
		{/if}
		{#if me.who?.authEnabled}
			<div class="face">
				<Avatar id={me.id} name={me.who.displayName} size={76} />
				<p class="sec">
					{#if shell.picture(me.id)}Your picture{account.data?.pictureFrom ? ` from ${account.data.pictureFrom}` : ''}. It changes here when you sign in again.
					{:else if !shell.picturesComing}You have no picture here. Set one at Discord, Google, or GitHub, and sign in again with that login.{/if}
				</p>
			</div>
		{/if}
		<State of={account}>
			{#snippet children(a)}
				<Section title="Logins">
					{#each a.logins ?? [] as l (l.actorId)}
						<Row title={l.label || l.provider} sub={[l.name, l.subject, l.canonical ? 'this account' : l.linkedAt ? `linked ${l.linkedAt}` : ''].filter(Boolean).join(', ')} status={l.handleUnverified ? 'Sign in with GitHub again to confirm the name' : undefined} tone="warning">
							{#snippet end()}
								{#if !l.canonical && a.linkingAvailable}
									<Btn
										label={`Unlink ${l.label || l.provider}`}
										confirm={{ title: `Unlink your ${l.label || l.provider} login?`, message: 'You are signed out everywhere and sign in again. Access that moved to this account when you linked it stays here.', ok: 'Unlink', danger: true }}
										onclick={() => submit('/account/unlink', 'alias', l.actorId ?? '')}>Unlink</Btn
									>
								{/if}
							{/snippet}
						</Row>
					{/each}
					{#each a.linkOptions ?? [] as o (o.key)}
						<Row title={o.label} sub={o.key === 'github' ? 'Not linked. Commits do not get your name yet' : 'Not linked'}>
							{#snippet end()}
								<Btn
									label={`Link ${o.label}`}
									confirm={{ title: `Link your ${o.label} login?`, message: `You sign in at ${o.label} to prove it is yours. Its project access, teams, sessions, and cases move to this account and don’t move back.`, ok: 'Continue' }}
									onclick={() => submit('/account/link', 'provider', o.key)}>Link</Btn
								>
							{/snippet}
						</Row>
					{/each}
					<KV label="Account ID" value={a.actorId} mono />
				</Section>
			{/snippet}
		</State>
		{#if me.who?.authEnabled}
			<PushSettings>
				{const discord = $derived(settings.data?.messages)}
				{#if discord?.canDiscord}
					<div class="switch"><Toggle label="New messages on Discord" help="Only who wrote, never the subject or text" bind:checked={() => discord.discord, (on) => void act(async () => (settings.data = await post('/account/settings/message-discord', { on }))).then((ok) => void (ok || settings.reload()))} /></div>
				{:else if discord && me.discord}<Row title="New messages on Discord" sub="Your account has no Discord login, so there is nowhere to send them" />{/if}
				<Row title="Ready to merge" sub="Choose projects on the Ship page" href="/ship" />
				{#if weekly.data?.notice?.available}
					<div class="switch"><Toggle label="Weekly summary" help="Once a week, in your inbox" bind:checked={() => !!weekly.data?.notice?.on, (on) => void act(async () => post('/weekly/notice', { on })).then(() => weekly.reload())} /></div>
				{/if}
			</PushSettings>
			<LoginTokens />
		{/if}
		{#if settings.data?.available}
			<Section title="Cursor" foot={settings.data.wakeOn ? undefined : 'Not used: messages to Grok Build agents are turned off on this server, in grokBuildHook in config.json.'}>
				<Row title="API key" sub={settings.data.cursorKeySet ? `Stored ${ago(settings.data.cursorKeySavedAt, true)}. Tells your Grok Build agent when a session is done` : 'Not set. Tells your Grok Build agent when a session is done'}>
					{#snippet end()}
						<Btn onclick={() => ((key = ''), (sheet = true))}>{settings.data?.cursorKeySet ? 'Replace' : 'Add'}</Btn>
						{#if settings.data?.cursorKeySet}
							<Btn label="Remove the key" confirm={{ title: 'Remove your Cursor API key?', message: 'Your Grok Build agents get no more messages from Grok Work until you add another.', ok: 'Remove', danger: true }} onclick={async () => { await post('/account/settings/cursor-key/clear'); await settings.reload(); }}>Remove</Btn>
						{/if}
					{/snippet}
				</Row>
			</Section>
		{:else if settings.data && me.who?.authEnabled}
			<Section title="Cursor"><Row sub="These settings are not available: the saved ones could not be read. The server’s log has the reason." /></Section>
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
		gap: 26px;
		width: 100%;
		max-width: 640px;
	}
	.face {
		display: flex;
		align-items: center;
		gap: 16px;
		font-size: var(--sub);
		line-height: 20px;
	}
	.switch {
		padding: 6px var(--bleed) 6px 0;
		border-top: 1px solid var(--line);
	}
	.switch + :global(.row) {
		border-top: 1px solid var(--line);
	}
	/* The column ends before the screen does, and so do its lines. */
	:global(:is([data-ui='mac'], [data-ui='pad'])) .col {
		--bleed: 0px;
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
		color: var(--stop);
	}
</style>
