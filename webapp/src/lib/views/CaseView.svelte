<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { label } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { prPath, sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CaseDetail, TrackedPR } from '#lib/types.ts';
	import { Btn, Field, FormSheet, KV, Markdown, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import Bullets from './Bullets.svelte';
	import CaseMail from './CaseMail.svelte';
	import RecordHead from './RecordHead.svelte';

	let { id, pane, onload }: { id: string; pane?: boolean; onload?: (c: CaseDetail) => void } = $props();
	// Older cases have no key and are only reachable by session.
	const one = new Resource<CaseDetail & { prs?: TrackedPR[] }>(() => (/^\d+$|^w_/.test(id) ? path('sessions', id) : path('cases', id)), {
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
</script>

<State of={one}>
	{#snippet children(c)}
		{const closed = $derived(!!c.closed || c.phase === 'closed')}
		{const engineering = $derived(c.phase === 'fixing' || c.phase === 'shipping')}
		{const owns = $derived(me.controls(c.ownerId, c.coOwnerIds))}
		{const mayLink = $derived(owns || me.canCase(c.project))}
		<div class="record">
			<div class="stack">
				<RecordHead title={c.customerTitle || c.goal || c.caseKey || c.sessionId} href={pane ? path('cases', c.caseKey || c.sessionId) : undefined}>
					{#snippet facts()}
						{#if c.caseKey}<span class="mono">{c.caseKey}</span>{/if}
						<Status text={c.phase} />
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
						{#if owns}<Btn danger onclick={() => show('close', '', 'answered')}>Close…</Btn>{/if}
					{/if}
					<CaseMail {c} {closed} {owns} />
				</RecordHead>
				<div class="record-grid">
					<div class="stack">
						{#if c.customerUpdate}<Section title="Last customer update" padded><Markdown text={c.customerUpdate} project={c.project} /></Section>{/if}
						{#if c.resolutionNote}<Section title="Resolution" padded><Markdown text={c.resolutionNote} project={c.project} /></Section>{/if}
						{#if c.dossier?.summary || c.dossier?.nextActions?.length}
							<Section title="What we know" padded>
								{#if c.dossier.summary}<Markdown text={c.dossier.summary} project={c.project} />{/if}
								{#if c.dossier.environment}<Bullets title="Environment" items={[c.dossier.environment]} />{/if}
								<Bullets title="Steps to reproduce" items={c.dossier.reproSteps} />
								<Bullets title="Evidence" items={c.dossier.evidence} />
								<Bullets title="Possible causes" items={c.dossier.hypotheses} />
								<Bullets title="Known bugs" items={c.dossier.knownBugHits} />
								<Bullets title="Next steps" items={c.dossier.nextActions} />
							</Section>
						{/if}
					</div>
					<div class="stack">
						<Section title="Details">
							<KV label="Project" value={c.project} />
							<KV label="Customer ref" value={c.customerRef} />
							<KV label="Reporter" value={c.reporterName || c.reporterId} />
							<KV label="Engineer" value={c.engineerName} />
							<KV label="Source" value={label(c.intakeSource)} />
							<KV label="Resolution" value={label(c.resolution)} />
							<KV label="SLA" value={c.sla?.detail} />
						</Section>
						{#if c.prs?.length}
							<Section title="Pull requests">
								{#each c.prs as pr (pr.url || pr.number)}
									<Row href={to(prPath(pr.owner, pr.repo, pr.number))} title={pr.title || `#${pr.number}`}>
										{#snippet meta()}<span class="mono">#{pr.number}</span><Status text={pr.state} />{#if pr.failing}<Status text="CI failing" />{/if}{/snippet}
									</Row>
								{/each}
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
				</div>
			</div>
		</div>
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
		options={[
			{ value: 'answered', label: 'Answered' },
			{ value: 'fixed', label: 'Fixed' },
			{ value: 'duplicate', label: 'Duplicate' },
			{ value: 'wontfix', label: 'Won’t fix' },
			{ value: 'escalated_external', label: 'Escalated outside' }
		]}
	/>
	<Field label="Note" rows={4} placeholder="Optional" bind:value={text} />
</FormSheet>
<FormSheet title="Reopen case" ok="Reopen" bind:open={shown('reopen').get, shown('reopen').set} submit={() => send('reopen', { phase: choice })}>
	<Field label="Go to" bind:value={choice} options={[{ value: 'investigate', label: 'Investigate' }, { value: 'fixing', label: 'Fixing' }]} />
</FormSheet>
<FormSheet title="Link a case" ok="Link" disabled={!text.trim()} bind:open={shown('link').get, shown('link').set} submit={() => send('link', { key: text.trim() })}>
	<Field label="Case key" placeholder="WEBAPP-14" help="Only cases in the same project can be linked." mono bind:value={text} />
</FormSheet>
