<script lang="ts">
	import { ago } from '#lib/format.ts';
	import { caseTrack } from '#lib/slashes.ts';
	import type { CaseDetail } from '#lib/types.ts';
	import { Track } from '#lib/ui/index.ts';
	import { clock, next } from './case.ts';
	// Where an open case is, and what has to happen next.
	let { c }: { c: CaseDetail } = $props();
	const steps = $derived.by(() => {
		const track = caseTrack(c);
		const end = c.sla?.resolution;
		const due = end?.active && !end.stopped ? clock(end).text : '';
		const notes = [c.openedAt ? ago(c.openedAt, true) : '', '', track[2].state ? '' : 'Or a fix', due];
		return track.map((s, i) => ({ ...s, note: s.note || notes[i] }));
	});
</script>

<section>
	<Track {steps} label="Progress of the case" />
	<p>{next(c)}</p>
</section>

<style>
	section {
		display: flex;
		flex-direction: column;
		gap: 16px;
	}
</style>
