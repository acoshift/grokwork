<script lang="ts">
	import type { Snippet } from 'svelte';
	import { ago } from '#lib/format.ts';
	import { push } from '#lib/push.svelte.ts';
	import type { PushDevice } from '#lib/types.ts';
	import { Btn, Row, Section, Status, Toggle } from '#lib/ui/index.ts';
	import { act, dialogs } from '#lib/ui/dialogs.svelte.ts';

	/** More choices about notices. */
	let { children }: { children?: Snippet } = $props();

	void push.load();
	let result = $state<{ text: string; bad: boolean }>();

	async function test(d: PushDevice) {
		result = undefined;
		const res = await push.test(d.id);
		const where = d.id === push.id ? push.here : d.name;
		if (res.gone) result = { bad: true, text: `${d.name} no longer takes notifications, so it was removed. Turn them on there again.` };
		else if (!res.ok) result = { bad: true, text: `Not sent: ${res.problem}.` };
		else result = { bad: false, text: `${res.service} took the test and should show it on ${where} within a minute. If nothing comes, check that ${where} allows notifications for Grok Work and that no Focus is on, then turn notifications off and on again there.` };
	}
	async function change(on: boolean) {
		const done = on ? await act(push.turnOn, 'Notifications are on.') : (await dialogs.confirm({ title: `Turn off notifications on ${push.here}?`, ok: 'Turn off' })) && (await act(() => push.remove(push.id)));
		// The switch has moved already. Reading again puts it back to what is true.
		if (!done) await push.load();
	}
	const status = (d: PushDevice) =>
		[d.id === push.id ? 'This device' : `Opened ${ago(d.seen, true)}`, d.problem ? `last one not sent: ${d.problem}` : d.sent ? `last sent ${ago(d.sent, true)}` : ''].filter(Boolean).join(', ');
</script>

<section id="notifications">
<Section title="Notifications" foot={push.info?.available ? 'Signing out on a device turns it off there.' : undefined}>
	{#if push.state === 'on' || push.state === 'off'}
		<div class="switch">
			<Toggle
				label="On this device"
				help={push.stopped && push.state === 'off' ? 'They were on here before. They end when you sign out, remove the device, or the browser drops them.' : 'The same notices as your inbox'}
				bind:checked={() => push.state === 'on', (on) => void change(on)}
			/>
		</div>
	{:else if push.state === 'blocked'}
		<Row title={`Blocked on ${push.here}`} sub={push.ios ? 'Open Settings, then Notifications, then Grok Work, and turn on Allow Notifications. Then come back here.' : 'Allow notifications for this site in your browser’s settings, and for the browser in the system’s settings. Then come back here.'}>
			{#snippet end()}<Btn onclick={push.load}>Check again</Btn>{/snippet}
		</Row>
	{:else if push.state === 'install'}
		<Row title="Add Grok Work to your Home Screen first" sub={`On ${push.here}, only an app on the Home Screen can get notifications. In Safari, tap Share, then Add to Home Screen. Open Grok Work from there and come back to this page.`} />
	{:else if push.state === 'address'}
		<Row title="Open Grok Work at its main address" sub={`Notifications work only at ${push.info?.origin}.`} />
	{:else if push.state === 'unsupported'}
		<Row title="This browser can’t show notifications" sub={push.ios ? 'It needs iOS 16.4 or later.' : 'Try another browser, or a window that is not private.'} />
	{:else if push.state === 'unavailable'}
		<Row sub={push.info?.reason} />
	{:else if push.error}
		<Row sub={push.error}>{#snippet end()}<Btn onclick={push.load}>Try again</Btn>{/snippet}</Row>
	{:else}<Row sub="Checking…" />{/if}

	{#each push.info?.devices ?? [] as d (d.id)}
		<Row title={d.name} sub={status(d)}>
			{#snippet end()}
				{#if d.problem}<Status text="Not sent" as="warning" />{/if}
				<Btn onclick={() => test(d)}>Send a test</Btn>
				{#if d.id !== push.id}<Btn plain icon="trash" label={`Remove ${d.name}`} confirm={{ title: `Remove ${d.name}?`, message: 'It gets no more notifications until you turn them on there again.', ok: 'Remove', danger: true }} onclick={() => push.remove(d.id)} />{/if}
			{/snippet}
		</Row>
	{/each}
	{#if result}<div class={['result', { bad: result.bad }]} role="status">{result.text}</div>{/if}
	{@render children?.()}
</Section>
</section>

<svelte:document onvisibilitychange={() => document.visibilityState === 'visible' && void push.load()} />

<style>
	.switch {
		padding: 4px var(--bleed) 6px 0;
	}
	.result {
		padding: 10px var(--bleed) 10px 0;
		border-top: 1px solid var(--line);
		font-size: var(--sub);
		line-height: 20px;
		color: var(--sec);
	}
	.bad {
		color: var(--stop);
	}
</style>
