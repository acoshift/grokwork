<script lang="ts">
	import { untrack } from 'svelte';
	import { me } from '#lib/me.svelte.ts';
	import type { Schedule } from '#lib/types.ts';
	import { Field, FormSheet, Segmented } from '#lib/ui/index.ts';
	import ModelField from './ModelField.svelte';

	interface Props {
		project: string;
		open?: boolean;
		schedule?: Schedule;
		submit: (body: Record<string, unknown>) => Promise<unknown>;
		ondone: () => unknown;
	}
	let { project, open = $bindable(false), schedule, submit, ondone }: Props = $props();

	const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
	const zones = [...new Set(['UTC', ...Intl.supportedValuesOf('timeZone')])];
	const here = Intl.DateTimeFormat().resolvedOptions().timeZone;
	const f = $state({ name: '', prompt: '', mode: '', model: '', every: 'week', time: '09:00', day: '1', timezone: here, limit: '' });
	let days = $state<number[]>([1]);
	$effect.pre(() => {
		if (!open) return;
		// Only as it opens: a refresh behind the form must not replace what was typed.
		untrack(() => {
			const s = schedule;
			Object.assign(f, {
				name: s?.name ?? '',
				prompt: s?.prompt ?? '',
				mode: s?.mode ?? '',
				model: s?.model ?? '',
				every: s?.every ?? 'week',
				time: s?.time ?? '09:00',
				day: String(s?.day || 1),
				timezone: s?.timezone ?? here,
				limit: s?.limitUsd ? String(s.limitUsd) : ''
			});
			days = s?.days?.length ? [...s.days] : [1];
		});
	});
	const mine = $derived(!schedule || schedule.ownerId === me.id);

	async function save() {
		const limit = f.limit.trim() ? Number(f.limit.replace(',', '.')) : 0;
		if (!Number.isFinite(limit) || limit < 0) throw new Error('The spending limit must be a number, such as 20.');
		await submit({
			name: f.name.trim(),
			prompt: f.prompt.trim(),
			every: f.every,
			time: f.time.trim(),
			timezone: f.timezone,
			limitUsd: limit,
			...(f.mode ? { mode: f.mode } : {}),
			...(f.model ? { model: f.model } : {}),
			...(f.every === 'week' ? { days: [...days] } : {}),
			...(f.every === 'month' ? { day: Number(f.day) } : {})
		});
		await ondone();
	}
</script>

<FormSheet
	title={schedule ? 'Edit schedule' : 'New schedule'}
	ok="Save"
	done="Saved."
	note={mine ? 'Each run is a new session with your access. Nobody has to be there.' : 'You did not make this schedule. When you save it, its runs have your access.'}
	disabled={!f.name.trim() || !f.prompt.trim() || (f.every === 'week' && !days.length)}
	bind:open
	submit={save}
>
	<Field label="Name" bind:value={f.name} autofocus placeholder="Weekly dependency update" />
	<Field label="Task" {project} rows={6} bind:value={f.prompt} placeholder="What should the agent do each time?" />
	<div class="group">
		<p class="label">How often</p>
		<Segmented label="How often" value={f.every} options={[{ value: 'hour', label: 'Hour' }, { value: 'day', label: 'Day' }, { value: 'week', label: 'Week' }, { value: 'month', label: 'Month' }]} onpick={(v) => (f.every = v)} />
	</div>
	{#if f.every === 'week'}
		<div class="group">
			<p class="label">On</p>
			<div class="days" role="group" aria-label="Days">
				{#each [1, 2, 3, 4, 5, 6, 0] as d (d)}
					<button type="button" aria-pressed={days.includes(d)} aria-label={DAYS[d]} onclick={() => (days = days.includes(d) ? days.filter((x) => x !== d) : [...days, d])}>{DAYS[d].slice(0, 3)}</button>
				{/each}
			</div>
		</div>
	{:else if f.every === 'month'}
		<Field label="Day of the month" bind:value={f.day} type="number" help="In a shorter month it runs on the last day." />
	{/if}
	<Field label="At" bind:value={f.time} placeholder="09:00" help={f.every === 'hour' ? 'Only the minutes count: 00:15 runs at a quarter past every hour.' : 'Hours and minutes, 00:00 to 23:59.'} />
	<Field label="Time zone" bind:value={f.timezone} options={zones.includes(f.timezone) ? zones : [f.timezone, ...zones]} />
	<Field
		label="How"
		bind:value={f.mode}
		options={[{ value: '', label: 'Project default' }, { value: 'fix', label: 'Fix' }, { value: 'investigate', label: 'Investigate' }, { value: 'explain', label: 'Explain' }, { value: 'plan', label: 'Plan' }, { value: 'operate', label: 'Operate' }]}
	/>
	<ModelField {project} bind:value={f.model} />
	<Field label="Limit for a month ($)" bind:value={f.limit} type="number" placeholder="No limit" help="No new run starts once its sessions have cost this much. It uses the prices in Settings, and runs are skipped while the cost of a model is not known." />
</FormSheet>

<style>
	.group {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.label {
		font-size: 15px;
		line-height: 20px;
		font-weight: 600;
	}
	.days {
		display: flex;
		gap: 5px;
	}
	button {
		flex: 1;
		min-width: 0;
		height: 44px;
		padding: 0;
		border: 0;
		border-radius: 16px;
		background: var(--fill);
		font-size: 14px;
		font-weight: 500;
	}
	[aria-pressed='true'] {
		background: var(--ink);
		color: var(--inv);
	}
	:global([data-ui='mac']) .label {
		font-size: 14px;
	}
	:global([data-ui='mac']) button {
		height: 34px;
		border-radius: 17px;
	}
</style>
