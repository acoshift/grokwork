<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { plural } from '#lib/format.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { WorktreeList } from '#lib/types.ts';
	import { Btn, Empty, Menu, Page, Row, Section, State, Status } from '#lib/ui/index.ts';

	let { project = '' }: { project?: string } = $props();
	const list = new Resource<WorktreeList>(() => (project ? path('projects', project, 'worktrees') : '/worktrees'), { live: ['worktrees'] });
	const rows = $derived(list.data?.worktrees ?? list.data?.items ?? []);
</script>

<Page title="Worktrees" subtitle={project} back={device.phone ? (project ? path('projects', project) : '/more') : undefined} status={list.data ? plural(rows.length, 'worktree') : ' '}>
	{#snippet actions()}
		{#if me.isAdmin && !project}
			<Menu
				label="Worktree actions"
				items={[
					{
						label: 'Remove idle worktrees…',
						disabled: !list.data?.idleTTLDays,
						icon: 'trash',
						danger: true,
						confirm: { title: 'Remove idle worktrees?', message: `Removes every worktree with no activity for ${plural(list.data?.idleTTLDays, 'day')}, and its branch. Work in them that was not pushed is lost.`, ok: 'Remove', danger: true },
						done: 'Idle worktrees removed.',
						onclick: async () => (await post('/worktrees/prune-idle'), list.reload())
					}
				]}
			/>
		{/if}
	{/snippet}
	<State of={list}>
		{#snippet children()}
			{#if list.data?.idleTTLDays}<p class="sec small">Removed after {plural(list.data.idleTTLDays, 'day')} with no activity.</p>{:else if list.data?.idleTTLDays === 0}<p class="sec small">Idle worktrees are kept. An admin can set a limit in Config.</p>{/if}
			{#if rows.length}
				<Section>
					{#each rows as w (w.project + w.threadId)}
						<Row title={w.branch || w.threadId} mono href={w.hasSession ? to(sessionPath(w.threadId)) : undefined}>
							{#snippet meta()}
								{#if !project}<span>{w.project}</span>{/if}
								{#if w.busy}<Status text="running" />{:else if w.idleFor}<span>idle {w.idleFor}</span>{/if}
								{#if w.idlePastTTL}<Status text="past idle limit" as="warning" />{/if}
								{#if !w.hasSession}<Status text="no session" as="warning" />{/if}
								{#if w.onDisk === false}<span>not on disk</span>{/if}
							{/snippet}
							{#snippet end()}
								{#if me.isAdmin && !w.busy}
									<Btn
										plain
										icon="trash"
										label="Remove worktree {w.branch}"
										confirm={{ title: 'Remove this worktree?', message: 'Its branch and its session are removed too. Work in it that was not pushed is lost.', ok: 'Remove', danger: true }}
										onclick={async () => (await post('/worktrees/prune', { threadId: w.threadId, project: w.project }), list.reload())}
									/>
								{/if}
							{/snippet}
						</Row>
					{/each}
				</Section>
			{:else}<Empty icon="worktrees" title="No worktrees" text="Each session that changes code gets one." />{/if}
		{/snippet}
	</State>
</Page>
