<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { ago, person } from '#lib/format.ts';
	import { device } from '#lib/device.svelte.ts';
	import { setParam } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { Schedule } from '#lib/types.ts';
	import { Act, type Col } from '#lib/ui/index.ts';
	import RecordBoard from './RecordBoard.svelte';
	import ScheduleForm from './ScheduleForm.svelte';
	import ScheduleView from './ScheduleView.svelte';
	import { nextText, sentence, stateOf, statusOf } from './schedule.ts';

	let { project }: { project: string } = $props();
	const base = $derived(path('projects', project, 'schedules'));
	const list = new Resource<{ schedules: Schedule[]; canCreate?: boolean }>(() => base, { live: ['schedules', 'history'] });
	const last = (s: Schedule) => s.runs.find((r) => r.sessionId);
	const when: Col<Schedule> = { label: 'When', width: 27, text: (s) => sentence(s.when), list: (s) => s.stopped || sentence(s.when) };
	const how: Col<Schedule> = {
		label: 'State',
		width: 11,
		status: true,
		text: (s) => statusOf(s).text,
		tone: (s) => statusOf(s).tone,
		list: (s) => (stateOf(s) === 'on' && s.nextAt ? `Next ${nextText(s)}` : statusOf(s).text)
	};
	// A list says the state first.
	const cols: Col<Schedule>[] = $derived([
		{ label: 'Name', width: 26, text: (s) => s.name },
		...(device.mac ? [when, how] : [how, when]),
		{ label: 'Next', width: 18, text: nextText, sort: (s) => Date.parse(s.nextAt ?? '9999-01-01'), list: false },
		{ label: 'Last', width: 9, text: (s) => ago(last(s)?.at, true), sort: (s) => -Date.parse(last(s)?.at ?? '1970-01-01'), list: false },
		{ label: 'Runs as', width: 10, text: (s) => person(s.ownerName, s.ownerId) }
	]);
	let adding = $state(false);
</script>

{#snippet actions()}
	{#if list.data?.canCreate}<Act icon="plus" label="New schedule" primary onclick={() => (adding = true)} />{/if}
{/snippet}

<RecordBoard
	title="Schedules"
	one="schedule"
	icon="clock"
	{project}
	of={list}
	rows={(d) => d.schedules}
	{cols}
	key={(s) => s.id}
	href={(s) => path('projects', project, 'schedules', s.id)}
	{actions}
	empty="A schedule starts a session at set times, such as a dependency update every Monday."
>
	{#snippet detail(id)}<ScheduleView {project} {id} pane ongone={() => setParam('sel', undefined)} />{/snippet}
</RecordBoard>

<ScheduleForm {project} bind:open={adding} submit={(d) => post(base, d)} ondone={() => list.reload()} />
