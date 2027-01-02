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

<Section title="Login tokens" count={live.length || undefined} foot="A token signs in as you, for an agent or another program. Anyone who has it can do what you can do. A read-only one can only look.">
	{#if list.error}<Row sub={list.error} />{/if}
	{#each live as t (t.id)}
		<Row title={t.id} mono sub={`Made ${t.created}, ${t.expiry === 'none' ? 'does not end' : `ends ${t.expiry}`}`}>
			{#snippet end()}
				{#if t.readOnly}<Status text="Read only" as="neutral" />{/if}
				{#if t.status === 'expired'}<Status text="Ended" as="neutral" />{/if}
				{#if t.canRevoke}
					<Btn label="Remove the token {t.id}" done="Token removed." confirm={{ title: 'Remove this login token?', message: 'Whatever signs in with it stops working.', ok: 'Remove', danger: true }} onclick={() => revoke(t.id)}>Remove</Btn>
				{/if}
			{/snippet}
		</Row>
	{/each}
	{#if list.data}
		<div class="make"><Btn onclick={() => ((expires = ''), (readOnly = false), (making = true))}>Make a token</Btn></div>
	{/if}
</Section>

<FormSheet title="New login token" ok="Make token" bind:open={making} submit={create}>
	<Field label="Last day it works" bind:value={expires} placeholder="2027-01-31" help="Empty means it does not end." autofocus />
	<Toggle label="Read only" help="For an agent that answers questions, over the user MCP. It can read everything you see in your projects, your private chats included, but changes nothing. It can't sign in to this site." bind:checked={readOnly} />
</FormSheet>

<Sheet title="Your login token" bind:open={() => !!secret, (v) => { if (!v) secret = ''; }}>
	<p>Copy it now. It is not shown again.</p>
	<code>{secret}</code>
	{#snippet footer()}{#if navigator.clipboard}<Btn primary done="Copied." onclick={() => navigator.clipboard.writeText(secret)}>Copy</Btn>{/if}<Btn onclick={() => (secret = '')}>Done</Btn>{/snippet}
</Sheet>

<style>
	.make {
		padding-top: 10px;
	}
	code {
		padding: 10px 12px;
		border-radius: 8px;
		background: var(--fill);
		overflow-wrap: anywhere;
		user-select: all;
	}
</style>
