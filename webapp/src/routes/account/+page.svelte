<script lang="ts">
	import { post } from '#lib/api.ts';
	import { ago } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { AccountPage, AccountSettings } from '#lib/types.ts';
	import { Btn, Field, FormSheet, KV, Page, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { device } from '#lib/device.svelte.ts';

	const account = new Resource<AccountPage>(() => '/account');
	const settings = new Resource<AccountSettings>(() => '/account/settings');
	let sheet = $state(false);
	let key = $state('');
</script>

<Page title="Account" subtitle={me.who?.displayName} back={device.phone ? '/more' : undefined}>
	<div class="col">
		<State of={account}>
			{#snippet children(a)}
				<Section title="You">
					<KV label="Name" value={a.displayName} />
					<KV label="Role" value={a.role} />
					<KV label="Account ID" value={a.actorId} mono />
				</Section>
				<Section title="Logins" foot="GitHub is how commits and pull requests get your name.">
					{#each a.logins ?? [] as l (l.actorId)}
						<Row title={l.label || l.provider} sub={[l.name, l.canonical ? 'this account' : l.linkedAt ? `linked ${ago(l.linkedAt)}` : ''].filter(Boolean).join(', ')}>
							{#snippet end()}{#if l.handleUnverified}<Status text="sign in with GitHub again to confirm the name" as="warning" />{/if}{/snippet}
						</Row>
					{/each}
					<Row title="Link or remove a login" href="/account" external />
					<Row title="Login tokens for agents" href="/account/tokens" external />
				</Section>
			{/snippet}
		</State>
		{#if settings.data?.available}
			<Section title="Grok Build" foot={settings.data.wakeOn ? 'Used to tell your Grok Build agent that a session it waits for has finished.' : 'Waking Grok Build agents is off on this server.'}>
				<Row title="Cursor API key" sub={settings.data.cursorKeySet ? `Stored ${ago(settings.data.cursorKeySavedAt)}` : 'Not set'}>
					{#snippet end()}
						<Btn onclick={() => ((key = ''), (sheet = true))}>{settings.data?.cursorKeySet ? 'Replace…' : 'Add…'}</Btn>
						{#if settings.data?.cursorKeySet}
							<Btn plain icon="trash" label="Remove the key" confirm={{ title: 'Remove your Cursor API key?', ok: 'Remove', danger: true }} onclick={async () => { await post('/account/settings/cursor-key/clear'); await settings.reload(); }} />
						{/if}
					{/snippet}
				</Row>
			</Section>
		{/if}
		<Section><Row title="Open the previous web UI" href="/" external /></Section>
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
</style>
