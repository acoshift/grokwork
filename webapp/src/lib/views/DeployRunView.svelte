<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { ago, exact, label, person, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { DeployRun } from '#lib/types.ts';
	import { Btn, KV, Page, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { deployEnded, deployTone, deployWord, stepTone, stepWord } from './deploys.ts';
	import AskAgent from './AskAgent.svelte';
	import LogBlock from './LogBlock.svelte';
	import RecordHead from './RecordHead.svelte';

	let { project, id, pane }: { project: string; id: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'deploys', id));
	const run = new Resource<DeployRun>(() => at, { live: ['deploy'], poll: (d) => (d && !deployEnded(d.status) ? 3000 : 0) });
	let shown = $state<number>();
	let asking = $state(false);
	const step = $derived(shown ?? Math.max(0, run.data?.currentStep ?? 0));
	const title = $derived(run.data ? [run.data.service || project, run.data.env].filter(Boolean).join(' to ') : 'Deploy');
	const over = $derived(deployEnded(run.data?.status));
	const redo = $derived(me.canDeploy && over && !!run.data?.canDeploy);
	const halt = $derived(me.canDeploy && !!run.data && !over);
	const ask = $derived(over && run.data?.status !== 'succeeded' && me.canStart(project));
</script>

{#snippet buttons(r: DeployRun)}
	{#if redo}
		<Btn
			primary
			confirm={{ title: `Deploy this commit to ${r.env} again?`, message: `${r.shortSha || sha7(r.sha)} runs again with the steps it ran before.`, ok: 'Deploy again' }}
			onclick={async () => {
				const n = await post<{ runId?: string }>(at + '/redeploy');
				if (n.runId) await open(path('projects', project, 'deploys', n.runId));
			}}>Deploy again…</Btn
		>
	{/if}
	{#if halt}<Btn danger confirm={{ title: 'Stop this deploy?', message: 'Steps that already ran are not undone.', ok: 'Stop deploy', danger: true }} onclick={async () => (await post(at + '/cancel'), run.reload())}>Stop…</Btn>{/if}
	{#if ask}<Btn primary={!redo} onclick={() => (asking = true)}>Ask an agent…</Btn>{/if}
{/snippet}

{#snippet body()}
	<State of={run}>
		{#snippet children(r)}
			<div class="record">
				<div class="stack">
					<RecordHead {title} href={pane ? at : undefined}>
						{#snippet facts()}<Status text={deployWord(r)} as={deployTone(r.status)} /><span>{r.subject || sha7(r.sha)}</span>{#if r.supersededBy}<span>replaced by a newer deploy</span>{/if}{/snippet}
						{#if pane}{@render buttons(r)}{/if}
					</RecordHead>
					{#if r.error && !(r.steps?.some((s) => s.status === 'failed') && /^step ".*" failed \(exit \d+\)$/.test(r.error))}<p class="del">{r.error}</p>{/if}
					{#if over && r.status !== 'succeeded' && r.live && r.live.runId !== r.id}<p><a class="mono" href={to(path('projects', project, 'deploys', r.live.runId))}>{r.live.shortSha}</a> is still live.</p>{/if}
					<div class="record-grid">
						<div class="stack">
							{#if r.steps?.length}
								<Section title="Steps">
									{#each r.steps as s, i (i)}
										<Row title={s.name || `Step ${i + 1}`} status={stepWord(s, over)} tone={stepTone(s, over)} sub={s.exitCode ? `exit ${s.exitCode}` : ''} selected={i === step} onclick={() => (shown = i)} />
									{/each}
								</Section>
								{#key step}
									{const now = $derived(r.steps[step])}
									{#if now?.error && now.error !== r.error}<p class="del">{now.error}</p>{/if}
									{#if now?.logTrunc}<p class="sec small">This step printed more than is kept, so its log is cut short.</p>{/if}
									<LogBlock title={now?.name || `step ${step + 1}`} url={at + '/log'} query={{ step }} running={!over && !deployEnded(now?.status)} />
								{/key}
							{:else}<p class="sec">{over ? 'No step ran.' : 'It waits for its turn.'}</p>{/if}
						</div>
						<Section title="Details">
							<KV label="Started by" value={[person(r.actorName, r.actorId), ago(r.queuedAt, true)].filter(Boolean).join(', ')} />
							<KV label="Commit" value={r.shortSha || sha7(r.sha)} mono />
							<KV label="Branch" value={r.ref} mono />
							<KV label="Queued" value={exact(r.queuedAt)} />
							{#if r.redeployOf}<KV label="Again after"><a class="mono" href={to(path('projects', project, 'deploys', r.redeployOf))}>{r.redeployOf}</a></KV>{/if}
							<KV label="Check" value={label(r.refCheck)} />
						</Section>
					</div>
				</div>
			</div>
			<AskAgent {project} title="Why did this deploy fail?" note="An agent reads the log and the code and says what to do. It deploys nothing." path={at + '/ask'} bind:open={asking} />
		{/snippet}
	</State>
{/snippet}

{#if pane}{@render body()}
{:else}
	{#snippet main()}{#if run.data}{@render buttons(run.data)}{/if}{/snippet}
	<Page {title} subtitle={project} inline late back={path('projects', project, 'deploys')} main={redo || halt || ask ? main : undefined}>{@render body()}</Page>
{/if}
