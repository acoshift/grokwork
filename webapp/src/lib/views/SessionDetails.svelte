<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { cost, exact, ago, label, person, plural, title, tokens, type Tone } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { fromServer, prPath, sessionPath, to } from '#lib/nav.ts';
	import type { BoundIssue, SessionDetail, SessionOverlap } from '#lib/types.ts';
	import { Btn, KV, Row, Section, Status } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import SessionFiles from './SessionFiles.svelte';

	let { s, controls, running, changed }: { s: SessionDetail; controls: boolean; running: boolean; changed: () => Promise<void> } = $props();
	const at = (...rest: string[]) => path('sessions', s.sessionId, ...rest);

	function issueLink(i: BoundIssue): { href?: string; external?: boolean } {
		const id = [i.customId, i.clickUpId, i.identifier, i.displayRef].find((v) => v && !v.includes('://'));
		if (s.project) {
			if (i.provider === 'clickup' && id) return { href: to(path('projects', s.project, 'clickup', id)) };
			if (i.provider === 'linear' && id) return { href: to(path('projects', s.project, 'linear', id)) };
			if (!i.provider?.match(/clickup|linear/) && i.number)
				return { href: to(path('projects', s.project, 'issues', i.number), { repo: i.owner && i.repo ? `${i.owner}/${i.repo}` : '' }) };
		}
		return i.url?.startsWith('https://') ? { href: i.url, external: true } : {};
	}
	const c = $derived(s.completion);
	const OVERLAP: Record<SessionOverlap['state'], { text: string; as: Tone }> = {
		conflict: { text: 'Conflicts', as: 'bad' },
		unknown: { text: 'Not committed yet', as: 'warning' },
		clean: { text: 'Merges cleanly', as: 'good' }
	};
	const LABELS = ['open', 'in_progress', 'blocked', 'needs_review', 'done', 'abandoned'];
</script>

<div class="stack">
	{#if s.prs?.length}
		<Section title="Pull requests">
			{#each s.prs as pr (pr.url || pr.number)}
				<Row href={pr.owner && pr.repo ? to(prPath(pr.owner, pr.repo, pr.number)) : fromServer(pr.url) || undefined} external={!(pr.owner && pr.repo)} title={pr.title || `#${pr.number}`}>
					{#snippet meta()}<span class="mono">#{pr.number}</span><Status text={pr.isDraft ? 'draft' : pr.state} />{#if pr.failing}<Status text="CI failing" />{/if}{/snippet}
				</Row>
			{/each}
			{#if me.canStart(s.project) && s.prs.length === 1 && s.prs[0].failing && s.prs[0].owner}
				<div class="pad">
					<Btn icon="bolt" onclick={async () => (await post(path('prs', s.prs![0].owner!, s.prs![0].repo!, s.prs![0].number!, 'address-ci'), { threadId: s.sessionId }), changed())}>Fix CI</Btn>
				</div>
			{/if}
		</Section>
	{/if}
	{#if s.overlaps?.length}
		<Section title="Same files in other sessions" foot="Checked every minute. The one that merges first is not affected.">
			{#each s.overlaps as o (o.sessionId)}
				{const st = $derived(OVERLAP[o.state])}
				<Row href={to(sessionPath(o.sessionId, s.project))} title={title(o.goal, o.sessionId)} sub={o.files.slice(0, 5).join(', ') + (o.fileCount > 5 ? ` and ${o.fileCount - 5} more` : '')}>
					{#snippet meta()}
						<Status text={st.text} as={st.as} />
						{#if o.running}<Status text="running" />{/if}
						{#if o.pr}<span class="mono">{o.pr.repo}#{o.pr.number}</span>{/if}
						<span>{o.ownerName || o.ownerId ? person(o.ownerName, o.ownerId) : ''}</span>
					{/snippet}
				</Row>
			{/each}
		</Section>
	{/if}
	{#if s.queue?.length}
		<Section title="Queue">
			{#each s.queue as item (item.taskId)}
				<Row title={person(item.authorName, item.authorId)} sub={[item.position ? `#${item.position}` : '', label(item.mode), item.intent].filter(Boolean).join(' · ')}>
					{#snippet end()}
						{#if controls || item.authorId === me.id}
							<Btn icon="close" plain label="Remove from the queue" onclick={async () => (await post(at('dequeue'), { taskId: item.taskId }), changed())} />
						{/if}
					{/snippet}
				</Row>
			{/each}
		</Section>
	{/if}
	{#if s.caseKey}
		<Section title="Case">
			<Row href={to(path('cases', s.caseKey))} title={s.caseKey} mono>{#snippet meta()}<Status text={s.phase || s.casePhase} />{/snippet}</Row>
		</Section>
	{/if}
	<Section title="Session">
		<KV label="Owner" value={person(s.ownerName, s.ownerId)} />
		{#if me.canControl && s.stored !== false}
			<KV label="Label">
				<select
					aria-label="Label"
					value={s.labelManual ? s.label : 'auto'}
					onchange={(ev) => {
						const v = ev.currentTarget.value;
						void act(async () => (await post(at('label'), { label: v }), changed()));
					}}
				>
					<option value="auto">{s.labelManual ? 'Automatic' : `Automatic (${label(s.label).toLowerCase()})`}</option>
					{#each LABELS as l (l)}<option value={l}>{label(l)}</option>{/each}
				</select>
			</KV>
		{:else}<KV label="Label" value={label(s.label)} />{/if}
		<KV label="Mode" value={label(s.mode)} />
		<KV label="Model" value={s.autoPending ? 'Auto' : s.model || s.agent} />
		{#if s.schedule}<KV label="Schedule"><a href={to(path('projects', s.project ?? '', 'schedules'), { sel: s.schedule.id })}>{s.schedule.name}</a></KV>{/if}
		{#if s.autoReason}<KV label="Auto" value={s.autoReason} />{/if}
		{#if s.startedAt}<KV label="Started"><span title={exact(s.startedAt)}>{ago(s.startedAt)}</span></KV>{/if}
		{#if s.spend?.turns}<KV label="Spend" value={`${cost(s.spend)} · ${tokens(s.spend.tokens)} tokens`} />{/if}
		{#if s.coOwnerIds?.length}<KV label="Co-owners" value={s.coOwnerIds.join(', ')} mono />{/if}
		{#if s.origin}<KV label="From" value={label(s.origin)} />{/if}
		<KV label="ID"><span class="id"><span class="mono">{s.sessionId}</span>{#if navigator.clipboard}<Btn plain icon="copy" label="Copy the session ID" done="Session ID copied." onclick={() => navigator.clipboard.writeText(s.sessionId)} />{/if}</span></KV>
		{#if s.discordUrl}<Row href={s.discordUrl} external title="Open in Discord" />{/if}
	</Section>
	{#if s.issues?.length}
		<Section title="Issues">
			{#each s.issues as i (i.url || i.displayRef)}
				<Row {...issueLink(i)} title={i.title || i.displayRef} sub={[i.keyword, i.title ? i.displayRef : ''].filter(Boolean).join(' ')} />
			{/each}
		</Section>
	{/if}
	{#if c && (c.status || c.fileCount || c.projectFiles?.length)}
		<Section title="Last run">
			{#if c.status}<KV label="Result"><Status text={c.status} /></KV>{/if}
			{#if c.fileCount}<KV label="Changes">{plural(c.fileCount, 'file')} <span class="add">+{c.insertions ?? 0}</span> <span class="del">−{c.deletions ?? 0}</span></KV>{/if}
			{#if c.uncommitted}<KV label="Worktree"><Status text="Uncommitted changes" /></KV>{/if}
			{#if c.risky?.length}<KV label="Risky paths" value={c.risky.join(', ')} mono />{/if}
			{#if c.projectFiles?.length}<KV label="Project files" value={c.projectFiles.join(', ')} mono />{/if}
			{#if c.projectFiles?.length && c.projectFilesShared}<Row sub="Another session was running too, so some of these changes may be its own." />{/if}
		</Section>
	{/if}
	{#if s.canVerify || s.lastVerify}
		<Section title="Checks">
			{#snippet actions()}
				{#if s.canVerify && !s.verifying && (controls || me.canStartFix(s.project))}<Btn disabled={running} onclick={async () => (await post(at('verify'), {}), changed())}>Run checks</Btn>{/if}
			{/snippet}
			{const v = $derived(s.lastVerify)}
			{const log = $derived(s.verifying ? s.verifyRunId : v?.runId)}
			{const href = $derived(log && s.project ? to(path('projects', s.project, 'checks', log)) : undefined)}
			{#if s.verifying}
				<Row {href} title="Running now">{#snippet meta()}<Status text="running" />{/snippet}</Row>
			{:else if v}
				<Row {href} title={v.name || 'Checks'}>{#snippet meta()}<Status text={v.ok ? 'passed' : 'failed'} /><span title={exact(v.at)}>{ago(v.at)}</span>{/snippet}</Row>
				{#if v.logTail && !v.ok}<pre>{v.logTail}</pre>{/if}
			{:else}
				<Row sub="Runs the project’s checks on the files that this session has now, also those that are not committed." />
			{/if}
		</Section>
	{/if}
	<Section title="Files" padded={!!(s.artifacts?.length || s.runFiles?.length)}>
		{#if s.artifacts?.length || s.runFiles?.length}
			<SessionFiles id={s.sessionId} files={s.artifacts} from="artifact" />
			<SessionFiles id={s.sessionId} files={s.runFiles} from="run" />
		{:else}<Row sub="Files the agent sends appear here." />{/if}
	</Section>
</div>

<style>
	.id {
		display: flex;
		align-items: center;
		gap: 4px;
	}
	.id .mono {
		min-width: 0;
	}
	.id :global(.btn) {
		margin-block: -8px;
	}
	select {
		max-width: 100%;
		padding: 2px 4px;
		border: 0;
		border-radius: 6px;
		background: var(--fill);
		color: var(--ink);
	}
	.pad {
		padding: 4px 16px 14px;
	}
	:global([data-ui='mac']) .pad {
		padding: 4px 0;
	}
	pre {
		padding: 10px 16px;
		overflow-x: auto;
		font-family: var(--mono);
		font-size: 12px;
	}
</style>
