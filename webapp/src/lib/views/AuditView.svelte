<script lang="ts">
	import { path } from '#lib/api.ts';
	import { ago, exact, label } from '#lib/format.ts';
	import { sessionPath, to } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { AuditRecord } from '#lib/types.ts';
	import { KV, Row, Section, State, Status } from '#lib/ui/index.ts';
	import { outcomeTone, who } from './audit.ts';
	import RecordHead from './RecordHead.svelte';

	let { id, pane }: { id: string; pane?: boolean } = $props();
	const row = new Resource<AuditRecord>(() => path('audit', id));
	// Everything in a row is text that someone else may have written, so all of it
	// is shown as it is, and nothing in it becomes a link.
</script>

<State of={row}>
	{#snippet children(r)}
		{const details = $derived(r.details.filter((d) => d.name !== 'project' || d.value !== r.project))}
		<div class="record">
			<div class="stack">
				<RecordHead title={r.label} href={pane ? path('audit', id) : undefined}>
					{#snippet facts()}<Status text={r.outcome === 'ok' ? 'done' : r.outcome} as={outcomeTone(r)} /><span>{ago(r.time)}</span>{/snippet}
				</RecordHead>
				{#if r.error}<Section title={r.outcome === 'refused' ? 'Why it was refused' : 'What went wrong'} padded><p class="text">{r.error}</p></Section>{/if}
				<Section>
					<KV label="When" value={exact(r.time)} />
					<KV label="Who" value={who(r)} />
					{#if r.actor !== 'anonymous' && who(r) !== r.actor}<KV label="ID" value={r.actor} mono />{/if}
					<KV label="Role" value={r.role} />
					<KV label="Project" value={r.project} />
					<KV label="Action" value={r.action} mono />
				</Section>
				{#if r.sessionId}<Section><Row icon="sessions" title="Open the session" href={to(sessionPath(r.sessionId, ''))} /></Section>{/if}
				{#if details.length}
					<Section title="Details" foot={r.detailsCut ? 'There is more than fits here.' : undefined}>
						{#each details as d (d.name)}<KV label={label(d.name.replace(/([a-z])([A-Z])/g, '$1 $2').toLowerCase())} value={d.value} />{/each}
					</Section>
				{/if}
			</div>
		</div>
	{/snippet}
</State>

<style>
	.text {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
</style>
