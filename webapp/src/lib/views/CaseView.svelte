<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { ago, exact, label, person, plain, title } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CaseDetail, SLAClock } from '#lib/types.ts';
	import { Btn, Field, FormSheet, KV, Markdown, Menu, type MenuItem, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import Bullets from './Bullets.svelte';
	import { clock, RESOLUTIONS, resolution } from './case.ts';
	import CaseEvents from './CaseEvents.svelte';
	import CaseSteps from './CaseSteps.svelte';
	import Clamp from './Clamp.svelte';
	import CopyLink from './CopyLink.svelte';
	import IssueRows from './IssueRows.svelte';
	import MessageForm from './MessageForm.svelte';
	import PullRows from './PullRows.svelte';
	import RecordHead from './RecordHead.svelte';
	import SessionFiles from './SessionFiles.svelte';

	let { id, pane, onload }: { id: string; pane?: boolean; onload?: (c: CaseDetail) => void } = $props();
	// Older cases have no key, and id is their session.
	const one = new Resource<CaseDetail>(() => path('cases', id), {
		live: ['cases', 'ship', 'history']
	});
	$effect(() => {
		if (one.data) onload?.(one.data);
	});

	type Form = 'escalate' | 'answer' | 'customer-update' | 'close' | 'reopen' | 'link';
	let form = $state<Form>();
	let text = $state('');
	let choice = $state('');
	function show(f: Form, first = '', value = '') {
		text = first;
		choice = value;
		form = f;
	}
	let writing = $state<'send' | 'handover'>();
	const more = (c: CaseDetail, closed: boolean, owns: boolean): MenuItem[] => [
		...(me.canWrite ? [{ label: 'Send to someone…', icon: 'inbox', onclick: () => (writing = 'send') } as const] : []),
		...(me.canWrite && !closed && (owns || c.engineerId === me.id) ? [{ label: 'Hand over…', icon: 'account', onclick: () => (writing = 'handover') } as const] : []),
		...(owns && !closed ? [{ label: 'Close…', icon: 'close', danger: true, gap: true, onclick: () => show('close', '', 'answered') } as const] : [])
	];
	const shown = (f: Form) => ({
		get: () => form === f,
		set: (v: boolean) => {
			if (!v) form = undefined;
		}
	});
	async function send(action: string, body: Record<string, unknown>) {
		const r = await post<{ assigned?: boolean; engineerId?: string; redacted?: string[] | null }>(path('sessions', one.data!.sessionId, 'case', action), body);
		if (action === 'escalate') dialogs.say(r.assigned ? 'Escalated. You are the engineer on this case.' : r.engineerId ? 'Escalated. It stays with its engineer.' : 'Escalated. It waits for an engineer to pick it up.');
		if (r.redacted?.length) dialogs.say(`Saved. Removed from the text: ${r.redacted.join(', ')}.`);
		await one.reload();
	}
	const known = ({ dossier: d }: CaseDetail) =>
		!!d && !!(d.summary || d.environment || [d.reproSteps, d.evidence, d.hypotheses, d.knownBugHits, d.nextActions].some((v) => v?.length));
</script>

{#snippet rest(c: CaseDetail)}<p class="small sec">This is only the first part. <a href={to(sessionPath(c.sessionId))}>Read all in the session</a></p>{/snippet}

{#snippet sla(name: string, k?: SLAClock)}
	{#if k?.active}
		{const now = $derived(clock(k))}
		<KV label={name}><span class={now.as} title={k.dueAt ? exact(k.dueAt) : undefined}>{now.text}</span></KV>
	{/if}
{/snippet}

<State of={one}>
	{#snippet children(c)}
		{const closed = $derived(!!c.closed || c.phase === 'closed')}
		{const engineering = $derived(c.phase === 'fixing' || c.phase === 'shipping')}
		{const owns = $derived(me.controls(c.ownerId, c.coOwnerIds))}
		{const questions = $derived((c.openQuestions ?? []).filter((q) => (q.status || 'open') === 'open'))}
		{const mayLink = $derived(owns || me.canCase(c.project))}
		<div class="record">
			<div class="stack">
				<RecordHead title={c.customerTitle || title(c.goal) || c.caseKey || c.sessionId} href={pane ? path('cases', c.caseKey || c.sessionId) : undefined}>
					{#snippet facts()}
						{#if c.caseKey}<span class="mono">{c.caseKey}</span>{/if}
						{#if closed}<Status text="closed" />{/if}
						<Status text={c.severity} />
						{#if c.sla?.badge}<Status text={c.sla.badge} as={c.sla.breached ? 'bad' : c.sla.held ? 'warning' : undefined} />{/if}
					{/snippet}
					<Btn icon="sessions" primary href={to(sessionPath(c.sessionId))}>Open session</Btn>
					{#if closed}
						{#if mayLink}<Btn onclick={() => show('reopen', '', 'investigate')}>Reopen…</Btn>{/if}
					{:else}
						{#if me.canEscalate(c.project) && !engineering}<Btn onclick={() => show('escalate')}>Escalate…</Btn>{/if}
						{#if me.canDraft(c.project) && !engineering}<Btn onclick={() => show('answer')}>Mark answered…</Btn>{/if}
						{#if me.canDraft(c.project)}<Btn onclick={() => show('customer-update', c.customerUpdate)}>Customer update…</Btn>{/if}
					{/if}
					<CopyLink to={c.caseKey ? path('c', c.caseKey) : path('cases', c.sessionId)} />
					{#if more(c, closed, owns).length}<Menu items={more(c, closed, owns)} label="More" />{/if}
				</RecordHead>
				{#if !closed}<CaseSteps {c} />{/if}
				<div class="record-grid three">
					<div class="stack">
						{#if closed}
							{const end = $derived(c.events?.find((e) => e.kind === 'closed'))}
							<Section title="Resolution">
								<Row title={resolution(c.resolution) || 'Closed'}>
									{#snippet meta()}
										{#if end?.by}<span>{person(end.by)}</span>{/if}
										{#if end}<span title={exact(end.at)}>{ago(end.at)}</span>{/if}
									{/snippet}
									{#if c.resolutionNote}<Markdown text={c.resolutionNote} project={c.project} />{/if}
								</Row>
							</Section>
						{/if}
						{#if !closed && questions.length}
							<Section title="Waiting for a decision">
								{#each questions as q (q.id)}<Row icon="ask" href={to(sessionPath(c.sessionId))} title={plain(q.text)} sub={q.options?.join(' · ')} />{/each}
							</Section>
						{/if}
						{#if c.report?.text || c.reportFiles?.length}
							<Section title={c.report?.intake ? 'What was reported' : 'First message'} padded>
								{#if c.report?.text}<Clamp><Markdown text={c.report.text} project={c.project} /></Clamp>{/if}
								{#if c.report?.truncated}{@render rest(c)}{/if}
								<SessionFiles id={c.sessionId} files={c.reportFiles} from={1} />
							</Section>
						{/if}
						{#if known(c)}
							<Section title="What we know" padded>
								{#if c.dossier?.summary}<Markdown text={c.dossier.summary} project={c.project} />{/if}
								{#if c.dossier?.environment}<Bullets title="Environment" items={[c.dossier.environment]} />{/if}
								<Bullets title="Steps to reproduce" items={c.dossier?.reproSteps} />
								<Bullets title="Evidence" items={c.dossier?.evidence} />
								<Bullets title="Possible causes" items={c.dossier?.hypotheses} />
								<Bullets title="Known bugs" items={c.dossier?.knownBugHits} />
								<Bullets title="Next steps" items={c.dossier?.nextActions} />
							</Section>
						{/if}
						{#if c.lastReply?.text}
							<Section title="Latest from the agent" padded>
								{#snippet actions()}<span class="small sec" title={exact(c.lastReply?.at)}>{ago(c.lastReply?.at)}</span>{/snippet}
								<Clamp><Markdown text={c.lastReply.text} project={c.project} /></Clamp>
								{#if c.lastReply.truncated}{@render rest(c)}{/if}
							</Section>
						{/if}
						{#if c.customerUpdate}<Section title="Last customer update" padded><Markdown text={c.customerUpdate} project={c.project} /></Section>{/if}
					</div>
					<div class="stack">
						{#if c.sla?.active}
							<Section title="SLA">
								{@render sla('First response', c.sla.firstResponse)}
								{@render sla('Resolution', c.sla.resolution)}
							</Section>
						{/if}
						<Section title="Details">
							<KV label="Project" value={c.project} />
							<KV label="Customer ref" value={c.customerRef} />
							<KV label="Reporter" value={person(c.reporterName, c.reporterId)} />
							<KV label="Owner" value={person(c.ownerName, c.ownerId)} />
							<KV label="Engineer" value={person(c.engineerName, c.engineerId) || (c.needsEngineer ? 'Nobody yet' : '')} />
							{#if c.openedAt}<KV label="Opened"><span title={exact(c.openedAt)}>{ago(c.openedAt)}</span></KV>{/if}
							<KV label="Source" value={label(c.intakeSource)} />
							{#if c.discordUrl}<Row href={c.discordUrl} external title="Open in Discord" />{/if}
						</Section>
						{#if c.prs?.length}<Section title="Pull requests"><PullRows prs={c.prs} /></Section>{/if}
						{#if c.issues?.length}<Section title="Issues"><IssueRows issues={c.issues} project={c.project} /></Section>{/if}
						{#if c.artifacts?.length || c.runFiles?.length}
							<Section title="Files" padded>
								<SessionFiles id={c.sessionId} files={c.artifacts} from="artifact" />
								<SessionFiles id={c.sessionId} files={c.runFiles} from="run" />
							</Section>
						{/if}
						{#if c.related?.length || mayLink}
							<Section title="Related cases">
								{#each c.related ?? [] as r (`${r.caseKey}${r.inbound}`)}
									<Row href={r.caseKey ? to(path('cases', r.caseKey)) : r.sessionId ? to(sessionPath(r.sessionId)) : undefined} title={r.title || r.caseKey || r.sessionId}>
										{#snippet meta()}<span class="mono">{r.caseKey}</span><Status text={r.phase} />{#if r.inbound}<span>links here</span>{/if}{/snippet}
										{#snippet end()}
											{#if mayLink && !r.inbound}<Btn icon="close" plain label="Remove link to {r.caseKey}" onclick={() => send('unlink', { key: r.caseKey })} />{/if}
										{/snippet}
									</Row>
								{/each}
								{#if mayLink}<Row onclick={() => show('link')} title="Link a case…" />{/if}
							</Section>
						{/if}
					</div>
					<!-- Last in one column, and under the text when there are two. -->
					{#if c.events?.length}<CaseEvents events={c.events} />{/if}
				</div>
			</div>
		</div>
		<MessageForm
			bind:open={() => !!writing, (v) => { if (!v) writing = undefined; }}
			project={c.project}
			subject={[c.caseKey, c.customerTitle || title(c.goal)].filter(Boolean).join(' ')}
			about={{ sessionId: c.sessionId }}
			handOver={writing === 'handover' ? c.sessionId : undefined}
		/>
	{/snippet}
</State>

<FormSheet title="Escalate to engineering" ok="Escalate" bind:open={shown('escalate').get, shown('escalate').set} submit={() => send('escalate', { note: text.trim() })}>
	<Field label="Note for the engineer" rows={4} placeholder="Optional" bind:value={text} />
</FormSheet>
<FormSheet title="Mark answered" ok="Mark answered" note="The resolution clock waits while the customer has the answer." bind:open={shown('answer').get, shown('answer').set} submit={() => send('answer', { note: text.trim() })}>
	<Field label="What you told the customer" rows={4} placeholder="Optional" bind:value={text} />
</FormSheet>
<FormSheet title="Customer update" ok="Save" note="Kept on the case. Sending it to the customer is up to you." disabled={!text.trim()} bind:open={shown('customer-update').get, shown('customer-update').set} submit={() => send('customer-update', { body: text.trim() })}>
	<Field label="Update" rows={6} bind:value={text} />
</FormSheet>
<FormSheet title="Close case" ok="Close case" bind:open={shown('close').get, shown('close').set} submit={() => send('close', { note: text.trim(), resolution: choice })}>
	<Field
		label="Resolution"
		bind:value={choice}
		options={RESOLUTIONS}
	/>
	<Field label="Note" rows={4} placeholder="Optional" bind:value={text} />
</FormSheet>
<FormSheet title="Reopen case" ok="Reopen" bind:open={shown('reopen').get, shown('reopen').set} submit={() => send('reopen', { phase: choice })}>
	<Field label="Go to" bind:value={choice} options={[{ value: 'investigate', label: 'Investigate' }, { value: 'fixing', label: 'Fixing' }]} />
</FormSheet>
<FormSheet title="Link a case" ok="Link" disabled={!text.trim()} bind:open={shown('link').get, shown('link').set} submit={() => send('link', { key: text.trim() })}>
	<Field label="Case key" placeholder="WEBAPP-14" help="Only cases in the same project can be linked." mono bind:value={text} />
</FormSheet>

<style>
	/* A new case has no text yet, and an empty column would leave its gap. */
	.three > :not(:has(*)) {
		display: none;
	}
	@container (min-width: 860px) {
		.three {
			grid-template-rows: auto 1fr;
		}
		.three > :nth-child(2) {
			grid-area: 1 / 2 / span 2;
		}
	}
	.bad {
		color: var(--red);
	}
	.warning {
		color: var(--orange);
	}
	.good {
		color: var(--green);
	}
</style>
