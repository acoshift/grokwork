<script lang="ts">
	import { post } from '#lib/api.ts';
	import { exact, label, type Tone } from '#lib/format.ts';
	import { to } from '#lib/nav.ts';
	import type { NextStep } from '#lib/types.ts';
	import { Btn, Icon, KV, Markdown, Row, Section, Sheet, Status } from '#lib/ui/index.ts';
	// What the agent does by itself later: one line over the message box, which opens the
	// list. A step is shown in the same sheet as the list it came from.
	interface Props {
		steps?: NextStep[];
		at: string;
		project: string;
		changed: () => Promise<unknown>;
	}
	let { steps = [], at, project, changed }: Props = $props();
	let open = $state(false);
	let id = $state('');
	const step = $derived(steps.find((s) => s.id === id));
	const stopped = (s: NextStep) => ['failed', 'cancelled', 'cut_off'].includes(s.state);
	const ended = $derived(steps.filter(stopped));
	const held = $derived(steps.filter((s) => s.state === 'held').length);
	const coming = $derived(steps.length - ended.length);
	const count = (n: number) => `${n} next ${n === 1 ? 'step' : 'steps'}`;
	function status(s: NextStep): [string | undefined, Tone] {
		if (s.state === 'held') return ['Needs you', 'warning'];
		if (s.state === 'started') return ['Starting', 'active'];
		return stopped(s) ? [label(s.state), 'bad'] : [undefined, 'neutral'];
	}
	// Also when it came too late, so that the sheet shows what happened.
	const write = (action: string, body?: Record<string, unknown>) => async () => {
		try {
			await post(at + action, body);
		} finally {
			await changed();
		}
	};
	const now = $derived(
		step?.do === 'pr_merge'
			? { title: 'Merge now?', message: 'It does not wait any longer. The merge still waits for checks.', ok: 'Merge' }
			: step?.do === 'deploy_trigger'
				? { title: 'Deploy now?', message: 'It does not wait any longer.', ok: 'Deploy' }
				: undefined
	);
</script>

{#if steps.length}
	<div class="bar">
		<button type="button" class="glass" onclick={() => ((id = ''), (open = true))}>
			<Icon name="clock" size={16} />
			<span class="sum">
				<span>{coming ? count(coming) : `${count(ended.length)} stopped`}</span>
				{#if held}<Status text="{held} {held === 1 ? 'needs' : 'need'} you" as="warning" />{/if}
				{#if coming && ended.length}<Status text="{ended.length} stopped" as="bad" />{/if}
			</span>
		</button>
	</div>

	{#snippet act()}
		{#if step?.state === 'held'}
			<Btn
				primary
				confirm={{ title: 'Merge anyway?', message: `It merges the pull request as it is now, at commit ${step.commit?.slice(0, 7)}. The merge still waits for checks.`, ok: 'Merge' }}
				onclick={write(`/${step.id}/start`, { commit: step.commit })}>Merge anyway</Btn
			>
		{:else}
			<Btn primary confirm={now} onclick={write(`/${step!.id}/start`)}>Start now</Btn>
		{/if}
		<Btn danger confirm={{ title: 'Remove this step?', message: 'The steps that wait for it go too.', ok: 'Remove', danger: true }} onclick={write(`/${step!.id}/cancel`)}>Cancel step</Btn>
	{/snippet}
	{#snippet clear()}<Btn onclick={write('/clear')}>Clear stopped steps</Btn>{/snippet}

	<Sheet title={step ? step.what : 'Next steps'} bind:open footer={step ? (['waiting', 'held'].includes(step.state) ? act : undefined) : ended.length ? clear : undefined}>
		{#if step}
			{const [text, tone] = $derived(status(step))}
			{#if steps.length > 1}<div class="back"><Btn plain icon="back" onclick={() => (id = '')}>All next steps</Btn></div>{/if}
			{#if text}<p><Status {text} as={tone} /></p>{/if}
			{#if step.waits && step.state === 'waiting'}<p>{step.waits}</p>{/if}
			{#if step.why}<p class={{ wait: step.state === 'waiting' }}>{step.why}</p>{/if}
			{#if step.pr}<div><Btn href={to(step.pr)}>Open the pull request</Btn></div>{/if}
			{#if step.message}<Section title="Message"><div class="text"><Markdown text={step.message} {project} /></div></Section>{/if}
			<div>
				<KV label="Mode" value={label(step.mode)} />
				<KV label="Model" value={step.model} />
				<KV label="Added" value={exact(step.createdAt)} />
			</div>
		{:else}
			<Section>
				{#each steps as s (s.id)}
					{const [text, tone] = $derived(status(s))}
					<Row title={s.what} status={text} {tone} sub={s.state === 'waiting' ? s.waits : s.why} onclick={() => (id = s.id)}>
						{#if s.state === 'waiting' && s.why}<span class="small wait">{s.why}</span>{/if}
					</Row>
				{/each}
			</Section>
		{/if}
	</Sheet>
{/if}

<style>
	.bar {
		display: flex;
		padding: 0 16px 10px;
	}
	button {
		display: flex;
		align-items: center;
		gap: 8px;
		min-width: 0;
		min-height: 44px;
		padding: 0 17px 0 14px;
		border: 0;
		border-radius: 22px;
		font-size: 15px;
		font-weight: 600;
		text-align: left;
	}
	.sum {
		display: flex;
		flex-wrap: wrap;
		gap: 0 10px;
	}
	/* The icon stands where the text under it starts. */
	.back {
		margin: -8px 0 -8px -18px;
	}
	.text {
		padding-right: var(--bleed);
	}
	.wait {
		color: var(--wait);
	}
	:global([data-ui='pad']) .bar,
	:global([data-ui='mac']) .bar {
		width: 100%;
		max-width: 760px;
		margin-inline: auto;
	}
	:global([data-ui='mac']) .bar {
		padding: 0 28px 8px;
	}
	:global([data-ui='mac']) button {
		min-height: 32px;
		padding: 0 14px 0 11px;
		border-radius: 16px;
		font-size: 13px;
	}
</style>
