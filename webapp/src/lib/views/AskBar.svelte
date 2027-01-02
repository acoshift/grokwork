<script lang="ts">
	import { flushSync, tick } from 'svelte';
	import { path, post } from '#lib/api.ts';
	import { here, open as goTo } from '#lib/nav.ts';
	import { Composer, Icon, Pop, Sheet } from '#lib/ui/index.ts';
	import type { Attachment } from '#lib/ui/files.ts';
	import { moveDraft, readDraft } from '#lib/ui/drafts.ts';

	// A message to the agent of any project, from the phone's first page.
	let { projects }: { /** The one to start with comes first. */ projects: string[] } = $props();
	let picked = $state('');
	const project = $derived(projects.includes(picked) ? picked : projects[0]);
	let open = $state(false);
	let sending = $state(false);
	let composer = $state<Composer>();
	// The chat page has the same name for it, so a message that was begun here waits there.
	const draft = (p: string) => 'agent:' + p;
	let went = $state(0);
	// Nothing tells when the draft changes, but it does so only in the sheet and by sending.
	const waiting = $derived.by(() => {
		void [open, went];
		const n = kept[project]?.length;
		return readDraft(draft(project)).trim() || (n ? (n === 1 ? '1 file' : `${n} files`) : '');
	});
	// By project, as the drafts are.
	let kept = $state.raw<Record<string, File[]>>({});

	function write() {
		// The message on its way is still in the box, and could go out twice.
		if (sending) return;
		// The list can put another project first at any time, but not under somebody who writes.
		picked = project;
		// An iPhone shows its keyboard only for a focus within the tap itself.
		flushSync(() => (open = true));
		composer?.focus();
	}
	/** Here the text is on the screen, so it goes along to the other project. */
	async function readdress(to: string) {
		moveDraft(draft(project), draft(to));
		if (to !== project) kept = { ...kept, [project]: [], [to]: [...(kept[to] ?? []), ...(kept[project] ?? [])] };
		picked = to;
		await tick();
		composer?.focus();
	}
	async function send(prompt: string, attachments: Attachment[]) {
		sending = true;
		try {
			await post(path('projects', project, 'agent'), { prompt, ...(attachments.length ? { attachments } : {}) });
		} finally {
			sending = false;
		}
	}
	function sent() {
		went++;
		// Whoever closed the sheet or left the page meanwhile wanted to be somewhere else.
		if (!open || here() !== '/') return;
		open = false;
		void goTo(path('projects', project, 'agent'));
	}
</script>

<div class="ask glass">
	<Pop label="Project" options={projects} value={project} onpick={(p) => (picked = p)} />
	<button type="button" class={['trunc', { waiting }]} onclick={write}>{waiting || 'Ask or tell the agent'}</button>
</div>

<Sheet title="Message to the {project} agent" bind:open>
	{#snippet head()}
		<Pop label="Project" options={projects} value={project} onpick={readdress} disabled={sending}>
			<span class="to trunc">To <b>{project}</b> agent</span><Icon name="updown" size={14} />
		</Pop>
	{/snippet}
	{#key project}
		<Composer bind:this={composer} label="Ask or tell the agent" draft={draft(project)} attach bind:files={() => kept[project] ?? [], (v) => (kept = { ...kept, [project]: v })} {project} {send} onsent={sent} sheet />
	{/key}
</Sheet>

<style>
	.ask {
		display: flex;
		align-items: center;
		gap: 4px;
		height: 50px;
		/* Over the tab bar. */
		margin: 0 16px calc(var(--dock) + 72px);
		padding: 0 3px;
		border-radius: 25px;
	}
	.ask > :global(.pop) {
		max-width: 50%;
		background: var(--pick);
	}
	button {
		flex: 1;
		height: 50px;
		padding: 0 14px 0 8px;
		border: 0;
		background: none;
		color: var(--sec);
		text-align: left;
	}
	.waiting {
		color: var(--ink);
	}
	.to {
		color: var(--sec);
		font-weight: 400;
	}
	b {
		color: var(--ink);
		font-weight: 600;
	}
</style>
