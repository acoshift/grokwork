<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { ago, exact, label, person, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { DeployRun } from '#lib/types.ts';
	import { Btn, KV, Section, State, Status } from '#lib/ui/index.ts';
	import LogBlock from './LogBlock.svelte';
	import RecordHead from './RecordHead.svelte';

	let { project, id, pane }: { project: string; id: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'deploys', id));
	const ended = (s?: string) => ['succeeded', 'failed', 'cancelled', 'interrupted', 'blocked'].includes(s ?? '');
	const run = new Resource<DeployRun>(() => at, { live: ['deploy'], poll: (d) => (d && !ended(d.status) ? 3000 : 0) });
	let shown = $state<number>();
	const step = $derived(shown ?? Math.max(0, run.data?.currentStep ?? 0));
</script>

<State of={run}>
	{#snippet children(r)}
		<div class="record">
			<div class="stack">
				<RecordHead title={r.subject || `${r.service || project} to ${r.env}`} href={pane ? at : undefined}>
					{#snippet facts()}<Status text={r.status} /><span>{[r.service, r.env].filter(Boolean).join(' to ')}</span><span class="mono">{r.shortSha || sha7(r.sha)}</span><span title={exact(r.queuedAt)}>{ago(r.queuedAt)}</span>{/snippet}
					{#if me.canDeploy}
						{#if ended(r.status)}
							{#if r.canDeploy}<Btn
								icon="deploys"
								confirm={{ title: `Deploy this commit to ${r.env} again?`, message: `${r.shortSha || sha7(r.sha)} runs again with the steps it ran before.`, ok: 'Redeploy' }}
								onclick={async () => {
									const n = await post<{ runId?: string }>(at + '/redeploy');
									if (n.runId) await open(path('projects', project, 'deploys', n.runId));
								}}>Redeploy…</Btn
							>{/if}
						{:else}
							<Btn danger icon="stop" confirm={{ title: 'Stop this deploy?', message: 'Steps that already ran are not undone.', ok: 'Stop deploy', danger: true }} onclick={async () => (await post(at + '/cancel'), run.reload())}>Stop…</Btn>
						{/if}
					{/if}
				</RecordHead>
				{#if r.error}<p class="del">{r.error}</p>{/if}
				<div class="record-grid">
					<div class="stack">
						{#if r.steps?.length}
							<Section title="Steps">
								{#each r.steps as s, i (i)}
									<button type="button" class={['step', 'row', { on: i === step }]} aria-pressed={i === step} onclick={() => (shown = i)}>
										<span class="grow">{s.name || `Step ${i + 1}`}</span>{#if s.exitCode}<span class="sec">exit {s.exitCode}</span>{/if}<Status text={s.status} />
									</button>
								{/each}
							</Section>
							{#key step}
								{const now = $derived(r.steps[step])}
								{#if now?.error}<p class="del">{now.error}</p>{/if}
								{#if now?.logTrunc}<p class="sec small">This step printed more than is kept, so its log is cut short.</p>{/if}
								<LogBlock title={r.steps[step]?.name || 'Log'} url={at + '/log'} query={{ step }} running={!ended(r.steps[step]?.status) && !ended(r.status)} />{/key}
						{/if}
					</div>
					<Section title="Details">
						<KV label="Started by" value={person(r.actorName, r.actorId)} />
						<KV label="Branch" value={r.ref} mono />
						<KV label="Commit" value={r.sha} mono />
						<KV label="Queued" value={exact(r.queuedAt)} />
						{#if r.redeployOf}<KV label="Redeploy of" value={r.redeployOf} mono />{/if}
						{#if r.supersededBy}<KV label="Now" value="Replaced by a newer deploy" />{/if}
						<KV label="Check" value={label(r.refCheck)} />
					</Section>
				</div>
			</div>
		</div>
	{/snippet}
</State>

<style>
	.step {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		min-height: 44px;
		padding: 8px 16px;
		border: 0;
		background: none;
		text-align: left;
	}
	.step + .step {
		border-top: 0.5px solid var(--line);
	}
	.on {
		background: var(--sel);
	}
	:global([data-ui='mac']) .step {
		min-height: 30px;
		padding: 4px 8px;
	}
</style>
