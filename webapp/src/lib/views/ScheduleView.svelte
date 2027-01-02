<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { label, person } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { Schedule } from '#lib/types.ts';
	import { Btn, Empty, KV, Menu, Page, Row, Section, State, Status, type MenuItem } from '#lib/ui/index.ts';
	import { leadPR, trackedWork } from '#lib/slashes.ts';
	import { prName } from './found.ts';
	import RecordHead from './RecordHead.svelte';
	import ScheduleForm from './ScheduleForm.svelte';
	import { nextText, runCost, sentence, spentText, statusOf } from './schedule.ts';

	let { project, id, pane, ongone }: { project: string; id: string; pane?: boolean; ongone: () => unknown } = $props();
	const list = $derived(path('projects', project, 'schedules'));
	const at = $derived(path('projects', project, 'schedules', id));
	const all = new Resource<{ schedules: Schedule[] }>(() => list, { live: ['schedules', 'history'] });
	let editing = $state(false);
	const s = $derived(all.data?.schedules.find((x) => x.id === id));
	const act = (what: string) => async () => {
		await post(`${at}/${what}`, {});
		await all.reload();
	};
	const more: MenuItem[] = [
		{ label: 'Edit…', icon: 'pencil', onclick: () => (editing = true) },
		{
			label: 'Delete…',
			icon: 'trash',
			danger: true,
			gap: true,
			confirm: { title: 'Delete this schedule?', message: 'It starts no more sessions. The ones it started stay.', ok: 'Delete', danger: true },
			onclick: async () => {
				await post(at + '/delete', {});
				await ongone();
			}
		}
	];
	const date = new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
	const status = (r: Schedule['runs'][number]) => (r.error ? 'failed' : r.skipped ? 'skipped' : r.running ? 'running' : r.label);
</script>

{#snippet buttons()}
	{#if s}
		<Btn primary done="Started." confirm={{ title: 'Run it now?', message: `It starts a session with the access of ${person(s.ownerName, s.ownerId)}. The next time stays the same.`, ok: 'Run now' }} onclick={act('run')}>Run now</Btn>
		{#if s.paused}<Btn onclick={act('resume')}>Resume</Btn>{:else}<Btn onclick={act('pause')}>Pause</Btn>{/if}
	{/if}
{/snippet}
{#snippet menu()}<Menu items={more} />{/snippet}

{#snippet one()}
	<State of={all}>
		{#snippet children()}
			{#if !s}
				<Empty title="This schedule is gone" />
			{:else}
				{const now = $derived(statusOf(s))}
				<div class="record">
					<div class="stack">
						<RecordHead title={s.name} href={pane ? at : undefined}>
							{#snippet facts()}<Status text={now.text} as={now.tone} /><span>{sentence(s.when)}</span><span>{s.timezone}</span>{/snippet}
							{#if pane && s.canManage}{@render buttons()}{@render menu()}{/if}
						</RecordHead>
						{#if s.stopped}<p class="warn">Stopped: {s.stopped}. Edit it to run it with your access, or resume it.</p>{/if}
						<Section title="Task"><p class="prompt">{s.prompt}</p></Section>
						<Section title="Last runs">
							{#each s.runs as r (r.at)}
								{const pr = $derived(leadPR(r.prs))}
								<Row href={r.sessionId ? to(sessionPath(r.sessionId, project)) : undefined} title={date.format(new Date(r.at))} trail={runCost(r)}>
									{#snippet meta()}
										<Status text={status(r)} as={status(r) === 'open' ? 'neutral' : undefined} />
										<span>{r.error || r.skipped}</span>
										{#if pr}<span>{prName(pr)}: {trackedWork(pr).text.toLowerCase()}</span>{/if}
										{#if r.by}<span>started by {person(r.by)}</span>{/if}
									{/snippet}
								</Row>
							{:else}
								<Row sub="It has not run yet." />
							{/each}
						</Section>
						<Section title="Details">
							{#if s.nextAt}<KV label="Next" value={nextText(s)} />{/if}
							<KV label="Runs as" value={person(s.ownerName, s.ownerId)} />
							<KV label="How" value={s.mode ? label(s.mode) : 'Project default'} />
							<KV label="Model" value={s.model || 'Default'} />
							{#if s.limitUsd}<KV label="Limit" value="${s.limitUsd} a month" />{/if}
							<KV label="This month" value={spentText(s)} />
							{#if s.unpriced?.length}<KV label="Not known" value="The cost of {s.unpriced.join(', ')}" />{/if}
						</Section>
					</div>
				</div>
				<ScheduleForm {project} schedule={s} bind:open={editing} submit={(b) => post(at, b)} ondone={() => all.reload()} />
			{/if}
		{/snippet}
	</State>
{/snippet}

{#if pane}{@render one()}
{:else}
	<Page title={s?.name ?? 'Schedule'} subtitle={project} inline late back={list} main={s?.canManage ? buttons : undefined} actions={s?.canManage ? menu : undefined}>{@render one()}</Page>
{/if}

<style>
	.prompt {
		max-width: 720px;
		padding-right: var(--bleed);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	.warn {
		font-weight: 500;
		color: var(--stop);
	}
</style>
