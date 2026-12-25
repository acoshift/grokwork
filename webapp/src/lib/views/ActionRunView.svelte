<script lang="ts">
	import { path, withQuery } from '#lib/api.ts';
	import { sha7 } from '#lib/format.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ActionRunDetail } from '#lib/types.ts';
	import { KV, Section, State, Status } from '#lib/ui/index.ts';
	import LogBlock from './LogBlock.svelte';
	import RecordHead from './RecordHead.svelte';
	import { repoSlug } from './repo';

	let { project, id, owner, repo, pane }: { project: string; id: string; owner?: string; repo?: string; pane?: boolean } = $props();
	const at = $derived(path('projects', project, 'actions', 'runs', id));
	const where = $derived(owner && repo ? { owner, repo } : {});
	const run = new Resource<ActionRunDetail>(() => withQuery(at, where), { poll: (d) => (d && d.status !== 'completed' ? 10_000 : 0) });
	let job = $state<number>();
	const picked = $derived(run.data?.jobs?.find((j) => j.id === job));
</script>

<State of={run}>
	{#snippet children(r)}
		<div class="record">
			<div class="stack">
				<RecordHead title={r.title || r.workflowName || `Run ${id}`} href={pane ? withQuery(path('projects', project, 'actions', id), { repo: repoSlug(owner, repo) }) : undefined} external={r.url}>
					{#snippet facts()}<Status text={r.conclusion || r.status} /><span>{r.workflowName}</span>{/snippet}
				</RecordHead>
				<div class="record-grid">
					<div class="stack">
						<Section title="Jobs">
							{#each r.jobs ?? [] as j (j.id)}
								<button type="button" class={{ on: j.id === job }} aria-expanded={j.id === job} onclick={() => (job = j.id === job ? undefined : j.id)}>
									<span class="grow">{j.name}</span><Status text={j.conclusion || j.status} />
								</button>
								{#if j.id === job}
									<ul>{#each j.steps ?? [] as s (s.number)}<li><span class="grow">{s.name}</span><Status text={s.conclusion || s.status} /></li>{/each}</ul>
								{/if}
							{/each}
						</Section>
						{#if picked}
							{#if picked.status !== 'completed'}
								<Section title="Log: {picked.name}" padded>
									<p class="sec">GitHub has the log only after the job ends.{#if picked.url?.startsWith('https://')} <a href={picked.url} target="_blank" rel="noopener noreferrer">Watch it on GitHub</a>{/if}</p>
								</Section>
							{:else}{#key picked.id}<LogBlock title={picked.name ?? ''} url={at + '/job'} query={{ job: picked.id, ...where }} href={picked.url} />{/key}{/if}
						{/if}
					</div>
					<Section title="Details">
						<KV label="Branch" value={r.branch} mono /><KV label="Commit" value={sha7(r.headSha)} mono /><KV label="Event" value={r.event} /><KV label="Attempt" value={r.attempt} />
					</Section>
				</div>
			</div>
		</div>
	{/snippet}
</State>

<style>
	button {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		min-height: 44px;
		padding: 8px 16px;
		border: 0;
		border-bottom: 0.5px solid var(--line);
		background: none;
		text-align: left;
	}
	.on {
		font-weight: 600;
	}
	ul {
		padding: 6px 16px 10px 28px;
		list-style: none;
		font-size: 13px;
		border-bottom: 0.5px solid var(--line);
	}
	li {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 4px 0;
	}
	:global([data-ui='mac']) button {
		min-height: 32px;
		padding: 4px 0;
	}
</style>
