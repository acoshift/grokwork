<script lang="ts">
	import { post } from '#lib/api.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { LoginToken } from '#lib/types.ts';
	import { Btn, Field, FormSheet, Row, Section, Sheet, Status, Toggle } from '#lib/ui/index.ts';

	const list = new Resource<{ tokens: LoginToken[] }>(() => '/account/tokens');
	let making = $state(false);
	let expires = $state('');
	let readOnly = $state(false);
	let secret = $state('');
	const live = $derived(list.data?.tokens.filter((t) => t.status !== 'revoked') ?? []);

	async function create() {
		secret = (await post<{ secret: string }>('/account/tokens', { expires: expires.trim(), readOnly })).secret;
		await list.reload();
	}
	async function revoke(id: string) {
		await post('/account/tokens/revoke', { id });
		await list.reload();
	}
</script>

<Section title="Login tokens" foot="A login token signs in as you, for the iOS app or an agent. Anyone who has it can do what you can. A read-only one is for agents, and can only look.">
	{#if list.error}<Row sub={list.error} />{/if}
	{#each live as t (t.id)}
		<Row title={t.id} mono sub={`Created ${t.created}, ${t.expiry === 'none' ? 'no expiry' : `expires ${t.expiry}`}`}>
			{#snippet end()}
				{#if t.readOnly}<Status text="read only" as="neutral" />{/if}
				{#if t.status === 'expired'}<Status text="expired" as="neutral" />{/if}
				{#if t.canRevoke}
					<Btn plain icon="trash" label="Revoke the token" done="Token revoked." confirm={{ title: 'Revoke this login token?', message: 'Whatever signs in with it stops working.', ok: 'Revoke', danger: true }} onclick={() => revoke(t.id)} />
				{/if}
			{/snippet}
		</Row>
	{/each}
	{#if list.data}
		<Row title={live.length ? 'Another token' : 'No login tokens'}>
			{#snippet end()}<Btn onclick={() => ((expires = ''), (readOnly = false), (making = true))}>Make token…</Btn>{/snippet}
		</Row>
	{/if}
</Section>

<FormSheet title="New login token" ok="Make token" bind:open={making} submit={create}>
	<Field label="Expiry date" bind:value={expires} placeholder="2027-01-31" help="The last day it works. Empty means it never expires." autofocus />
	<Toggle label="Read only" help="For an agent that answers questions, over the user MCP. It can read everything you see in your projects, your private chats included, but changes nothing. It can't sign in to this site or the iOS app." bind:checked={readOnly} />
</FormSheet>

<Sheet title="Your login token" bind:open={() => !!secret, (v) => { if (!v) secret = ''; }}>
	<p>Copy it now. It is not shown again.</p>
	<code>{secret}</code>
	{#snippet footer()}{#if navigator.clipboard}<Btn primary done="Copied." onclick={() => navigator.clipboard.writeText(secret)}>Copy</Btn>{/if}<Btn onclick={() => (secret = '')}>Done</Btn>{/snippet}
</Sheet>

<style>
	code {
		padding: 10px 12px;
		border-radius: 8px;
		background: var(--fill);
		overflow-wrap: anywhere;
		user-select: all;
	}
</style>
