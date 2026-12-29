<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { ago, exact, label, person } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { Schedule } from '#lib/types.ts';
	import { Btn, Empty, KV, Row, Section, State, Status } from '#lib/ui/index.ts';
	import RecordHead from './RecordHead.svelte';
	import ScheduleForm from './ScheduleForm.svelte';
	import { nextText, sentence, stateOf } from './schedule.ts';

	let { project, id, pane, ongone }: { project: string; id: string; pane?: boolean; ongone: () => unknown } = $props();
	const list = $derived(path('projects', project, 'schedules'));
	const at = $derived(path('projects', project, 'schedules', id));
	const all = new Resource<{ schedules: Schedule[] }>(() => list, { live: ['schedules', 'history'] });
	let editing = $state(false);
	const act = (what: string) => async () => {
		await post(`${at}/${what}`, {});
		await all.reload();
	};
</script>

<State of={all}>
	{#snippet children(d)}
		{const s = $derived(d.schedules.find((x) => x.id === id))}
		{#if !s}
			<Empty icon="clock" title="This schedule is gone" />
		{:else}
			<div class="record">
				<div class="stack">
					<RecordHead title={s.name} href={pane ? at : undefined}>
						{#snippet facts()}<Status text={stateOf(s)} as={s.stopped ? 'bad' : undefined} /><span>{sentence(s.when)}</span>{/snippet}
						{#if s.canManage}
							<Btn icon="play" done="Started." confirm={{ title: 'Run it now?', message: `It starts a session with the access of ${person(s.ownerName, s.ownerId)}. The next time stays the same.`, ok: 'Run now' }} onclick={act('run')}>Run now</Btn>
							{#if s.paused}<Btn onclick={act('resume')}>Resume</Btn>{:else}<Btn onclick={act('pause')}>Pause</Btn>{/if}
							<Btn icon="pencil" onclick={() => (editing = true)}>Edit</Btn>
							<Btn
								icon="trash"
								danger
								confirm={{ title: 'Delete this schedule?', message: 'It starts no more sessions. The ones it started stay.', ok: 'Delete', danger: true }}
								onclick={async () => {
									await post(at + '/delete', {});
									await ongone();
								}}>Delete</Btn
							>
						{/if}
					</RecordHead>
					{#if s.stopped}<p class="warn">Stopped: {s.stopped}. Edit it to run it with your access, or resume it.</p>{/if}
					<Section title="Task" padded><p class="prompt">{s.prompt}</p></Section>
					<Section title="Details">
						{#if s.nextAt}<KV label="Next" value={nextText(s)} />{/if}
						<KV label="Time zone" value={s.timezone} />
						<KV label="Runs as" value={person(s.ownerName, s.ownerId)} />
						<KV label="Mode" value={s.mode ? label(s.mode) : 'Project default'} />
						<KV label="Model" value={s.model || 'Default'} />
						{#if s.limitUsd}
							<KV label="This month" value={`$${(s.spentUsd ?? 0).toFixed(2)} of $${s.limitUsd}`} />
							{#if s.unpriced?.length}<KV label="Cost not known for" value={s.unpriced.join(', ')} />{/if}
						{/if}
					</Section>
					<Section title="Runs">
						{#each s.runs as r (r.at)}
							<Row href={r.sessionId ? to(sessionPath(r.sessionId, project)) : undefined} title={exact(r.at)} sub={r.error || (r.skipped ? `Skipped: ${r.skipped}` : undefined)}>
								{#snippet meta()}
									{#if r.error}<Status text="failed" />{:else if r.skipped}<Status text="skipped" />{:else}<Status text={r.running ? 'running' : r.label} />{/if}
									{#if r.by}<span>started by {person(r.by)}</span>{/if}
									<span>{ago(r.at)}</span>
								{/snippet}
							</Row>
						{:else}
							<Row sub="It has not run yet." />
						{/each}
					</Section>
				</div>
			</div>
			<ScheduleForm {project} schedule={s} bind:open={editing} submit={(b) => post(at, b)} ondone={() => all.reload()} />
		{/if}
	{/snippet}
</State>

<style>
	.prompt {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	.warn {
		padding: 10px 14px;
		border-radius: 10px;
		background: color-mix(in srgb, var(--red) 11%, transparent);
	}
</style>
