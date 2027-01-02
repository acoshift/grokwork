<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param, sessionPath, to } from '#lib/nav.ts';
	import { plural } from '#lib/format.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { WorktreeList, WorktreeRow } from '#lib/types.ts';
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
			: !w.hasSession
				? ({ status: 'No session', tone: 'warning' } as const)
				: w.idlePastTTL
					? ({ status: 'Past the limit', tone: 'warning' } as const)
					: ({ status: w.idleFor ? `Idle for ${w.idleFor}` : 'Idle', tone: 'neutral' } as const);
	const facts = (w: WorktreeRow) => [project ? '' : w.project, (w.idlePastTTL || !w.hasSession) && !w.busy && w.idleFor ? `idle for ${w.idleFor}` : '', w.onDisk === false ? 'not on disk' : ''].filter(Boolean).join(', ');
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
								confirm={{ title: 'Remove this worktree?', message: 'Its branch and its session are removed too. Work in it that was not pushed is lost.', ok: 'Remove', danger: true }}
								onclick={async () => (await post('/worktrees/prune', { threadId: w.threadId, project: w.project }), list.reload())}
							/>
						{/snippet}
						<Row title={w.branch || w.threadId} mono href={w.hasSession ? to(sessionPath(w.threadId)) : undefined} {...state(w)} sub={facts(w)} end={me.isAdmin && !w.busy ? remove : undefined} />
					{/each}
				</Section>
			{:else}<Empty icon="worktrees" title="No worktrees" text="Each session that changes code gets one." />{/if}
			{#if me.isAdmin && !project}
				{#if days}
					<div class="idle">
						<Btn
							confirm={{ title: 'Remove idle worktrees?', message: `Removes every worktree with no activity for ${plural(days, 'day')}, and its branch. Work in them that was not pushed is lost.`, ok: 'Remove', danger: true }}
							done="Idle worktrees removed."
							onclick={async () => (await post('/worktrees/prune-idle'), list.reload())}>Remove idle ones…</Btn
						>
						<p class="sec small">In all projects, and only those without work for {plural(days, 'day')}.</p>
					</div>
				{:else if days === 0}<p class="sec small">Set a limit in <a href={to('/config')}>Config</a> to have idle ones removed.</p>{/if}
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
