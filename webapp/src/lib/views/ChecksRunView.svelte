<script lang="ts">
	import { get, path, post, withQuery } from '#lib/api.ts';
	import { ago, exact, person, sha7 } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, prPath, sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ChecksRun, PRDetail } from '#lib/types.ts';
	import { Btn, KV, Menu, Page, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { checksEnded, checksOf, checksResult, checksTone, serverCheckTone, serverCheckWord, took } from './checks.ts';
	import LogBlock from './LogBlock.svelte';
	import RecordHead from './RecordHead.svelte';
	import { start } from './start';

	let { project, id, pane }: { project: string; id: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'checks', id));
	const run = new Resource<ChecksRun>(() => at, { live: ['checks'], poll: (d) => (d && !checksEnded(d.status) ? 5000 : 0) });
	let picked = $state<string>();
	// Until somebody picks one: what went wrong, then what runs now.
	const name = $derived(picked ?? ['failed', 'running', 'passed'].map((s) => run.data?.checks.find((c) => c.status === s)?.name).find(Boolean) ?? run.data?.checks[0]?.name);

	const may = $derived(me.canStart(project));
	const pr = (r: ChecksRun, ...rest: string[]) => path('prs', r.owner, r.repo, r.number, ...rest);
	const record = (r: ChecksRun) => (r.session ? { label: 'Open session', href: to(sessionPath(r.session, project)) } : r.number ? { label: 'Open pull request', href: to(prPath(r.owner, r.repo, r.number), { project }) } : undefined);
	async function fix(r: ChecksRun) {
		const now = await get<PRDetail>(withQuery(pr(r), { project }));
		await start(pr(r, 'address-ci'), { project, ...(now.fixHits?.length ? { threadId: now.fixHits[0].sessionId } : {}) });
	}
	async function again(r: ChecksRun) {
		const next = await post<{ id?: string }>(pr(r, 'checks'), { project });
		if (next.id) await open(path('projects', project, 'checks', next.id));
	}
</script>

{#snippet buttons(r: ChecksRun)}
	{const link = $derived(record(r))}
	{const broken = $derived(r.status === 'failed' && !!r.number && !r.session && may)}
	{#if broken}<Btn primary confirm={{ title: 'Fix the failing checks?', message: 'An agent reads the logs, fixes the code, and pushes to this branch.', ok: 'Fix' }} onclick={() => fix(r)}>Fix with an agent</Btn>
	{:else if link}<Btn primary={checksEnded(r.status)} href={link.href}>{link.label}</Btn>{/if}
	{#if !checksEnded(r.status)}{#if may}<Btn danger onclick={async () => (await post(at + '/stop', {}), run.reload())}>Stop</Btn>{/if}
	{:else if r.number && !r.session && may}<Btn done="The newest commit is checked again." onclick={() => again(r)}>Run again</Btn>{/if}
{/snippet}

{#snippet menu(r: ChecksRun)}
	{const link = $derived(record(r))}
	{#if link && r.status === 'failed' && !r.session && may}<Menu items={[{ label: link.label, icon: 'pull', href: link.href }]} />{/if}
{/snippet}

{#snippet body()}
	<State of={run}>
		{#snippet children(r)}
			<div class="record">
				<div class="stack">
					<RecordHead title={r.title || checksOf(r)} href={pane ? at : undefined}>
						{#snippet facts()}<Status text={checksResult(r)} as={checksTone(r)} />{#if pane}<span>{checksOf(r)}</span>{/if}{#if r.session}<span>files of a session</span>{:else}<span>commit <span class="mono">{sha7(r.sha)}</span>{r.merged && r.base ? ` merged into ${r.base}` : ''}</span>{/if}<span title={exact(r.queuedAt)}>{ago(r.queuedAt, true)}</span>{/snippet}
						{#if pane}{@render buttons(r)}{@render menu(r)}{/if}
					</RecordHead>
					{#if r.waiting}<p class="sec">{r.waiting}</p>{/if}
					{#if r.note}<p class={r.status === 'failed' ? 'del' : 'sec'}>{r.note}</p>{/if}
					<div class="record-grid">
						<div class="stack">
							{#if r.checks.length}
								<Section>
									{#each r.checks as c (c.name)}
										<Row
											title={c.name}
											status={serverCheckWord(c)}
											tone={serverCheckTone(c)}
											sub={[c.exitCode ? `exit ${c.exitCode}` : '', c.from ? 'from an earlier run' : '', c.status === 'skipped' ? 'no changed file is in its paths' : ''].filter(Boolean).join(', ')}
											trail={took(c.seconds)}
											selected={c.name === name}
											onclick={() => (picked = c.name)}
										/>
									{/each}
								</Section>
								{#key name}
									{const c = $derived(r.checks.find((x) => x.name === name))}
									{#if c}
										{#if c.error}<p class="del">{c.error}</p>{/if}
										{#if c.from}<p class="sec">It passed on the same files before, so it did not run again. <a href={to(path('projects', project, 'checks', c.from))}>Show that run</a></p>{/if}
										{#if c.status !== 'skipped'}
											{#if c.logCut}<p class="sec small">It printed more than is kept, so the middle of its log is missing.</p>{/if}
											<LogBlock title={c.name} url={at + '/log'} query={{ check: c.name }} running={!checksEnded(c.status)} />
										{/if}
										<Section title="Command of {c.name}"><pre class="log">{c.run}</pre></Section>
									{/if}
								{/key}
							{/if}
						</div>
						<Section title="Details">
							<KV label="Started by" value={r.by ? person(r.byName, r.by) : r.agent ? 'The agent' : r.ship ? 'The push to the main branch' : 'A new commit'} />
							<KV label="Took" value={took(r.seconds)} />
							<KV label="Branch" value={r.branch} mono />
							<KV label="Into" value={r.base} mono />
							{#if !r.session}<KV label="Commit" value={sha7(r.sha)} mono />{/if}
							{#if r.baseSha && r.base}<KV label="Checked with" value={r.conflict ? 'The branch alone, because it conflicts' : `${r.base} at ${sha7(r.baseSha)}${r.merged ? ', merged' : ''}`} />{/if}
							<KV label="Queued" value={exact(r.queuedAt)} />
							<KV label="Started" value={exact(r.startedAt)} />
							{#if r.reportError}<KV label="GitHub" value="Not told: {r.reportError}" />
							{:else if r.told !== undefined}<KV label="GitHub" value={r.told ? 'Told' : r.reports ? 'Not told yet' : 'Not told, off in Settings'} />{/if}
						</Section>
					</div>
				</div>
			</div>
		{/snippet}
	</State>
{/snippet}

{#if pane}{@render body()}
{:else}
	{#snippet actions()}{#if run.data}{@render menu(run.data)}{/if}{/snippet}
	{#snippet main()}{#if run.data}{@render buttons(run.data)}{/if}{/snippet}
	<Page title={run.data?.title || 'Checks'} subtitle={run.data ? checksOf(run.data) : project} inline late back={path('projects', project, 'checks')} {actions} main={run.data && (record(run.data) || (may && !checksEnded(run.data.status))) ? main : undefined}>{@render body()}</Page>
{/if}

<style>
	pre {
		margin: 6px var(--bleed) 0 0;
	}
</style>
