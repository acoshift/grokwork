<script lang="ts">
	import { me } from '#lib/me.svelte.ts';
	import type { CaseDetail } from '#lib/types.ts';
	import { Btn } from '#lib/ui/index.ts';
	import MessageForm from './MessageForm.svelte';
	// The buttons that send a case to somebody, or hand it over.
	let { c, closed, owns }: { c: CaseDetail; closed: boolean; owns: boolean } = $props();
	let writing = $state<'send' | 'handover'>();
</script>

{#if me.canWrite && c.project}
	<Btn onclick={() => (writing = 'send')}>Send to someone…</Btn>
	{#if !closed && (owns || c.engineerId === me.id)}<Btn onclick={() => (writing = 'handover')}>Hand over…</Btn>{/if}
	<MessageForm
		bind:open={() => !!writing, (v) => { if (!v) writing = undefined; }}
		project={c.project}
		subject={[c.caseKey, c.customerTitle || c.goal].filter(Boolean).join(' ')}
		about={{ sessionId: c.sessionId }}
		handOver={writing === 'handover' ? c.sessionId : undefined}
	/>
{/if}
