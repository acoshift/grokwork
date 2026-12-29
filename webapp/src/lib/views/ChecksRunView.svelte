<script lang="ts">
	import { path, post, withQuery } from '#lib/api.ts';
	import { ago, exact, person, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { prPath, sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ChecksRun } from '#lib/types.ts';
	import { Btn, KV, Section, State, Status } from '#lib/ui/index.ts';
	import { checksEnded, checksOf, took } from './checks.ts';
	import LogBlock from './LogBlock.svelte';
	import RecordHead from './RecordHead.svelte';

	let { project, id, pane }: { project: string; id: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'checks', id));
	const run = new Resource<ChecksRun>(() => at, { live: ['checks'], poll: (d) => (d && !checksEnded(d.status) ? 5000 : 0) });
	let picked = $state<string>();
	// Until somebody picks one: what went wrong, then what runs now.
	const name = $derived(picked ?? ['failed', 'running', 'passed'].map((s) => run.data?.checks.find((c) => c.status === s)?.name).find(Boolean) ?? run.data?.checks[0]?.name);
</script>

<State of={run}>
	{#snippet children(r)}
		<div class="record">
			<div class="stack">
				<RecordHead title={r.title || checksOf(r)} href={pane ? at : undefined}>
					{#snippet facts()}<Status text={r.status} /><span class={r.session ? undefined : 'mono'}>{checksOf(r)}</span>{#if !r.session}<span class="mono">{sha7(r.sha)}</span>{/if}<span title={exact(r.queuedAt)}>{ago(r.queuedAt)}</span>{/snippet}
					{#if r.session}<Btn href={to(sessionPath(r.session, project))}>Session</Btn>{:else if r.number}<Btn href={to(prPath(r.owner, r.repo, r.number), { project })}>Pull request</Btn>{/if}
					{#if !checksEnded(r.status) && me.canStart(project)}<Btn danger icon="stop" onclick={async () => (await post(at + '/stop', {}), run.reload())}>Stop</Btn>{/if}
				</RecordHead>
				{#if r.waiting}<p class="sec">{r.waiting}</p>{/if}
				{#if r.note}<p class={r.status === 'failed' ? 'del' : 'sec'}>{r.note}</p>{/if}
				<div class="record-grid">
					<div class="stack">
						{#if r.checks.length}
							<Section title="Checks">
								{#each r.checks as c (c.name)}
									<button type="button" class={['check', { on: c.name === name }]} aria-pressed={c.name === name} onclick={() => (picked = c.name)}>
										<span class="grow">{c.name}</span>{#if c.exitCode}<span class="sec">exit {c.exitCode}</span>{/if}<span class="sec nums">{took(c.seconds)}</span><Status text={c.status} as={c.status === 'skipped' ? 'neutral' : undefined} />
									</button>
								{/each}
							</Section>
							{#key name}
								{const c = $derived(r.checks.find((x) => x.name === name))}
								{#if c}
									{#if c.error}<p class="del">{c.error}</p>{/if}
									{#if c.from}<p class="sec">It passed on the same files before, so it did not run again. <a href={to(path('projects', project, 'checks', c.from))}>Show that run</a></p>{/if}
									{#if c.status === 'skipped'}<p class="sec">The change touches none of this check’s paths.</p>
									{:else}
										{#if c.logCut}<p class="sec small">It printed more than is kept, so the middle of its log is missing.</p>{/if}
										<LogBlock title={c.name} url={at + '/log'} query={{ check: c.name }} running={!checksEnded(c.status)} />
									{/if}
									<Section title="Command"><pre>{c.run}</pre></Section>
								{/if}
							{/key}
						{/if}
					</div>
					<Section title="Details">
						<KV label="Branch" value={r.branch} mono />
						<KV label="Into" value={r.base} mono />
						{#if !r.session}<KV label="Commit" value={r.sha} mono />{/if}
						<KV label="Started by" value={r.by ? person(r.byName, r.by) : r.agent ? 'The agent' : r.ship ? 'The push to the main branch' : 'A new commit'} />
						{#if r.baseSha && r.base}<KV label="Checked with" value={r.conflict ? 'The branch alone, because it conflicts' : `${r.base} at ${sha7(r.baseSha)}${r.merged ? ', merged' : ''}`} />{/if}
						<KV label="Queued" value={exact(r.queuedAt)} />
						<KV label="Started" value={exact(r.startedAt)} />
						<KV label="Took" value={took(r.seconds)} />
					</Section>
				</div>
			</div>
		</div>
	{/snippet}
</State>

<style>
	.check {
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
	.check + .check {
		border-top: 0.5px solid var(--line);
	}
	.on {
		background: var(--sel);
	}
	:global([data-ui='mac']) .check {
		min-height: 30px;
		padding: 4px 8px;
	}
	pre {
		padding: 12px 16px;
		overflow-x: auto;
		font-family: var(--mono);
		font-size: 12px;
		line-height: 18px;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	:global([data-ui='mac']) pre {
		padding: 10px 0;
	}
</style>
