<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { ago, exact, label, person, plain, title } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CaseDetail, SLAClock } from '#lib/types.ts';
	import { Btn, Field, FormSheet, KV, Markdown, Menu, Page, type MenuItem, Person, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import Bullets from './Bullets.svelte';
	import { clock, late, RESOLUTIONS, resolution } from './case.ts';
	import CaseEvents from './CaseEvents.svelte';
	import CaseSteps from './CaseSteps.svelte';
	import Clamp from './Clamp.svelte';
	import CopyLink from './CopyLink.svelte';
	import IssueRows from './IssueRows.svelte';
	import MessageForm from './MessageForm.svelte';
	import PullRows from './PullRows.svelte';
	import RecordHead from './RecordHead.svelte';
	import SessionFiles from './SessionFiles.svelte';

	// On its own page it draws the page too, and in a pane only what is in it.
	let { id, pane }: { id: string; pane?: boolean } = $props();
	// Older cases have no key, and id is their session.
	const one = new Resource<CaseDetail>(() => path('cases', id), {
		live: ['cases', 'ship', 'history']
	});
	const back = $derived.by(() => {
		if (shell.previous.endsWith('/cases') || shell.previous === '/today') return shell.previousURL;
		return one.data?.project && !device.phone ? path('projects', one.data.project, 'cases') : '/cases';
	});
	const name = (c: CaseDetail) => c.customerTitle || title(c.goal) || c.caseKey || c.sessionId;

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
	const isClosed = (c: CaseDetail) => !!c.closed || c.phase === 'closed';
	const isEngineering = (c: CaseDetail) => c.phase === 'fixing' || c.phase === 'shipping';
	const owns = (c: CaseDetail) => me.controls(c.ownerId, c.coOwnerIds);
	const mayLink = (c: CaseDetail) => owns(c) || me.canCase(c.project);
	let copier = $state<CopyLink>();
	const menu = $derived.by((): MenuItem[] => {
		const c = one.data;
		if (!c) return [];
		const open = !isClosed(c);
		return [
			{ label: 'Open session', icon: 'sessions', href: to(sessionPath(c.sessionId)) },
			...(c.discordUrl && me.discord ? [{ label: 'Open in Discord', icon: 'external', href: c.discordUrl } as const] : []),
			{ label: 'Copy link', icon: 'copy', onclick: () => copier?.copy() },
			...(open && me.canDraft(c.project) && !isEngineering(c) ? [{ label: 'Mark answered…', icon: 'check', gap: true, onclick: () => show('answer') } as const] : []),
			...(mayLink(c) ? [{ label: 'Link a case…', icon: 'cases', onclick: () => show('link') } as const] : []),
			...(me.canWrite ? [{ label: 'Send to someone…', icon: 'inbox', gap: true, onclick: () => (writing = 'send') } as const] : []),
			...(me.canWrite && open && (owns(c) || c.engineerId === me.id) ? [{ label: 'Hand over…', icon: 'account', onclick: () => (writing = 'handover') } as const] : []),
			...(open && owns(c) ? [{ label: 'Close case…', icon: 'close', danger: true, gap: true, onclick: () => show('close', '', 'answered') } as const] : [])
		];
	});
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

<!-- What people do most, the first one as the main action. -->
{#snippet mainFor(c: CaseDetail)}
	{#if isClosed(c)}
		{#if mayLink(c)}<Btn primary onclick={() => show('reopen', '', 'investigate')}>Reopen…</Btn>{/if}
		<Btn primary={!mayLink(c)} href={to(sessionPath(c.sessionId))}>Open session</Btn>
	{:else}
		{const write = $derived(me.canDraft(c.project))}
		{const escalate = $derived(me.canEscalate(c.project) && !isEngineering(c))}
		{#if write}<Btn primary onclick={() => show('customer-update', c.customerUpdate)}>Write to customer</Btn>{/if}
		{#if escalate}<Btn primary={!write} onclick={() => show('escalate')}>Escalate</Btn>{/if}
		{#if !device.phone || !write || !escalate}<Btn primary={!write && !escalate} href={to(sessionPath(c.sessionId))}>Open session</Btn>{/if}
	{/if}
{/snippet}

{#snippet body()}
<State of={one}>
	{#snippet children(c)}
		{const closed = $derived(isClosed(c))}
		{const questions = $derived((c.openQuestions ?? []).filter((q) => (q.status || 'open') === 'open'))}
		<div class="record">
			<div class="stack">
				<RecordHead title={name(c)} href={pane ? path('cases', c.caseKey || c.sessionId) : undefined}>
					{#snippet facts()}
						{#if c.caseKey}<span>{c.caseKey}</span>{/if}
						{#if closed}<Status text="Closed" as="neutral" />{:else if c.sla?.breached}<Status text={late(c.sla.badge)} as="bad" />{/if}
						{#if c.severity}<span>{c.severity}</span>{/if}
						{#if c.customerRef}<span>from {c.customerRef}</span>{/if}
					{/snippet}
					{#if pane}
						{@render mainFor(c)}
						<Menu items={menu} label="Case actions" />
					{/if}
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
										{#if end}<span title={exact(end.at)}>{ago(end.at, true)}</span>{/if}
									{/snippet}
									{#if c.resolutionNote}<Markdown text={c.resolutionNote} project={c.project} />{/if}
								</Row>
							</Section>
						{/if}
						{#if !closed && questions.length}
							<Section title="Waiting for a decision">
								{#each questions as q (q.id)}<Row href={to(sessionPath(c.sessionId))} title={plain(q.text)} sub={q.options?.join(', ')} />{/each}
							</Section>
						{/if}
						{#if known(c)}
							<Section title="What we know" padded foot={c.dossier?.updatedAt ? `From the agent, ${ago(c.dossier.updatedAt, true)}. It can be wrong.` : 'From the agent. It can be wrong.'}>
								{#if c.dossier?.summary}<Markdown text={c.dossier.summary} project={c.project} />{/if}
								{#if c.dossier?.environment}<Bullets title="Environment" items={[c.dossier.environment]} />{/if}
								<Bullets title="Steps to reproduce" items={c.dossier?.reproSteps} />
								<Bullets title="Evidence" items={c.dossier?.evidence} />
								<Bullets title="Possible causes" items={c.dossier?.hypotheses} />
								<Bullets title="Known bugs" items={c.dossier?.knownBugHits} />
								<Bullets title="Next steps" items={c.dossier?.nextActions} />
							</Section>
						{/if}
						{#if c.customerUpdate}<Section title="Last words to the customer" padded><Markdown text={c.customerUpdate} project={c.project} /></Section>{/if}
						{#if c.report?.text || c.reportFiles?.length}
							<Section title={c.report?.intake ? 'From the customer' : 'First message'} padded>
								{#if c.report?.text}<Clamp><Markdown text={c.report.text} project={c.project} /></Clamp>{/if}
								{#if c.report?.truncated}{@render rest(c)}{/if}
								<SessionFiles id={c.sessionId} files={c.reportFiles} from={1} />
							</Section>
						{/if}
						{#if c.lastReply?.text}
							<Section title="Latest from the agent" padded>
								{#snippet actions()}<span class="small sec" title={exact(c.lastReply?.at)}>{ago(c.lastReply?.at, true)}</span>{/snippet}
								<Clamp><Markdown text={c.lastReply.text} project={c.project} /></Clamp>
								{#if c.lastReply.truncated}{@render rest(c)}{/if}
							</Section>
						{/if}
					</div>
					<div class="stack">
						{#if c.sla?.active}
							<Section title="Deadlines">
								{@render sla('First answer', c.sla.firstResponse)}
								{@render sla('Solved', c.sla.resolution)}
							</Section>
						{/if}
						<Section title="Details">
							<KV label="Project" value={c.project} />
							<KV label="Customer ref" value={c.customerRef} />
							{#if c.reporterName || c.reporterId}<KV label="Reporter"><Person id={c.reporterId} name={c.reporterName} /></KV>{/if}
							{#if c.ownerName || c.ownerId}<KV label="Owner"><Person id={c.ownerId} name={c.ownerName} /></KV>{/if}
							{#if c.engineerName || c.engineerId || c.needsEngineer}<KV label="Engineer">{#if c.engineerName || c.engineerId}<Person id={c.engineerId} name={c.engineerName} />{:else}<span class="warning">Nobody yet</span>{/if}</KV>{/if}
							{#if c.openedAt}<KV label="Opened"><span title={exact(c.openedAt)}>{ago(c.openedAt, true)}</span></KV>{/if}
							<KV label="Source" value={label(c.intakeSource)} />
							<KV label="Session"><a href={to(sessionPath(c.sessionId))}>Open</a></KV>
						</Section>
						{#if c.prs?.length}<Section title="Pull requests"><PullRows prs={c.prs} /></Section>{/if}
						{#if c.issues?.length}<Section title="Issues"><IssueRows issues={c.issues} project={c.project} /></Section>{/if}
						{#if c.artifacts?.length || c.runFiles?.length}
							<Section title="Files" padded>
								<SessionFiles id={c.sessionId} files={c.artifacts} from="artifact" />
								<SessionFiles id={c.sessionId} files={c.runFiles} from="run" />
							</Section>
						{/if}
						{#if c.related?.length}
							<Section title="Related cases">
								{#each c.related ?? [] as r (`${r.caseKey}${r.inbound}`)}
									<Row href={r.caseKey ? to(path('cases', r.caseKey)) : r.sessionId ? to(sessionPath(r.sessionId)) : undefined} title={r.title || r.caseKey || r.sessionId}>
										{#snippet meta()}<span>{r.caseKey}</span><Status text={r.phase} />{#if r.inbound}<span>links here</span>{/if}{/snippet}
										{#snippet end()}
											{#if mayLink(c) && !r.inbound}<Btn icon="close" plain label="Remove link to {r.caseKey}" onclick={() => send('unlink', { key: r.caseKey })} />{/if}
										{/snippet}
									</Row>
								{/each}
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
{/snippet}

{#if pane}{@render body()}
{:else}
	{const c = $derived(one.data)}
	<Page title={c ? name(c) : id} subtitle={c?.project} inline late {back}>
		{#snippet actions()}<Menu items={menu} label="Case actions" />{/snippet}
		{#snippet main()}{#if one.data}{@render mainFor(one.data)}{/if}{/snippet}
		{@render body()}
	</Page>
{/if}
{#if one.data}<CopyLink bind:this={copier} to={one.data.caseKey ? path('c', one.data.caseKey) : path('cases', one.data.sessionId)} bare />{/if}

<FormSheet title="Escalate to engineering" ok="Escalate" bind:open={shown('escalate').get, shown('escalate').set} submit={() => send('escalate', { note: text.trim() })}>
	<Field label="Note for the engineer" rows={4} placeholder="Optional" bind:value={text} />
</FormSheet>
<FormSheet title="Mark answered" ok="Mark answered" note="The resolution clock waits while the customer has the answer." bind:open={shown('answer').get, shown('answer').set} submit={() => send('answer', { note: text.trim() })}>
	<Field label="What you told the customer" rows={4} placeholder="Optional" bind:value={text} />
</FormSheet>
<FormSheet title="Write to customer" ok="Save" note="Kept on the case. Sending it to the customer is up to you." disabled={!text.trim()} bind:open={shown('customer-update').get, shown('customer-update').set} submit={() => send('customer-update', { body: text.trim() })}>
	<Field label="Message" rows={6} bind:value={text} />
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
		color: var(--stop);
	}
	.warning {
		color: var(--wait);
	}
</style>
