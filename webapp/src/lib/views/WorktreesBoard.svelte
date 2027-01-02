<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, sessionPath, to } from '#lib/nav.ts';
	import { bytes, plural } from '#lib/format.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { PruneIdleResult, WorktreeList, WorktreeRow } from '#lib/types.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';
	import { Btn, Empty, Page, Row, Section, State } from '#lib/ui/index.ts';
	import ProjectPick from './ProjectPick.svelte';

	let { project = '' }: { project?: string } = $props();
	const list = new Resource<WorktreeList>(() => (project ? path('projects', project, 'worktrees') : '/worktrees'), { live: ['worktrees'] });
	const only = $derived(project ? '' : param('project'));
	const rows = $derived((list.data?.worktrees ?? list.data?.items ?? []).filter((w) => !only || w.project === only));
	const days = $derived(list.data?.idleTTLDays);
	const rule = $derived(days ? `removed after ${plural(days, 'day')} without work` : days === 0 ? 'idle ones are kept' : undefined);
	const state = (w: WorktreeRow) =>
		w.busy
			? ({ status: 'In use', tone: 'active' } as const)
			: w.unsaved
				? ({ status: 'Work that is not saved', tone: 'warning' } as const)
			: !w.hasSession
				? ({ status: 'No session', tone: 'warning' } as const)
				: w.idlePastTTL
					? ({ status: 'Past the limit', tone: 'warning' } as const)
					: ({ status: w.idleFor ? `Idle for ${w.idleFor}` : 'Idle', tone: 'neutral' } as const);
	const facts = (w: WorktreeRow) => [project ? '' : w.project, w.ownerName, (w.idlePastTTL || !w.hasSession || w.unsaved) && !w.busy && w.idleFor ? `idle for ${w.idleFor}` : '', w.onDisk === false ? 'not on disk' : '', w.sizeBytes ? bytes(w.sizeBytes) : ''].filter(Boolean).join(', ');
</script>

{#snippet controls()}<ProjectPick />{/snippet}
<Page title="Worktrees" subtitle={project ? [project, rule].filter(Boolean).join(', ') : rule && rule[0].toUpperCase() + rule.slice(1)} back={device.phone ? (project ? path('projects', project) : '/more') : undefined} controls={!project && (me.who?.projects.length ?? 0) > 1 ? controls : undefined}>
	<State of={list}>
		{#snippet children()}
			{#if rows.length}
				<Section>
					{#each rows as w (w.project + w.threadId)}
						{#snippet remove()}
							<Btn
								plain
								icon="trash"
								label="Remove worktree {w.branch}"
								confirm={{ title: 'Remove this worktree?', message: w.unsaved ? 'It has work that is nowhere else, and that work is lost. Its branch and its session are removed too.' : w.unsaved === false ? 'Its branch and its session are removed too. Its work is saved elsewhere.' : 'Its branch and its session are removed too. Work in it that was not pushed is lost.', ok: 'Remove', danger: true }}
								onclick={async () => (await post('/worktrees/prune', { threadId: w.threadId, project: w.project }), list.reload())}
							/>
						{/snippet}
						<Row title={w.title || w.branch || w.threadId} mono={!w.title} href={w.hasSession ? to(sessionPath(w.threadId)) : undefined} {...state(w)} sub={facts(w)} end={me.isAdmin && !w.busy ? remove : undefined} />
					{/each}
				</Section>
			{:else}<Empty icon="worktrees" title="No worktrees" text="Each session that changes code gets one." />{/if}
			{#if me.isAdmin && !project}
				{#if days}
					<div class="idle">
						<Btn
							confirm={{ title: 'Remove idle worktrees?', message: `Removes every worktree without work for ${plural(days, 'day')}, and its branch. One with work that is nowhere else stays.`, ok: 'Remove', danger: true }}
							onclick={async () => {
								const r = await post<PruneIdleResult>('/worktrees/prune-idle');
								dialogs.say(`${r.count ? `${plural(r.count, 'worktree')} removed` : 'Nothing to remove'}${r.kept ? `. ${r.kept} kept, because their work is nowhere else` : ''}.`);
								await list.reload();
							}}>Remove idle ones…</Btn
						>
						<p class="sec small">In all projects. A worktree with work that is not saved elsewhere is never removed by itself.</p>
					</div>
				{:else if days === 0}<p class="sec small">Set a limit in <a href={to('/config')}>Settings</a> to have idle ones removed.</p>{/if}
			{/if}
		{/snippet}
	</State>
</Page>

<style>
	.idle {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 8px;
	}
</style>
