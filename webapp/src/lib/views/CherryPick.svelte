<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { open } from '#lib/nav.ts';
	import { sha7 } from '#lib/format.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CherryPickJob, CherryPickResult } from '#lib/types.ts';
	import { Btn, Empty, Page, Section, State, Status } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';

	let { project, id }: { project: string; id: string } = $props();
	const at = (...rest: string[]) => path('projects', project, 'cherrypick', id, ...rest);
	const commits = $derived(path('projects', project, 'commits'));
	const job = new Resource<CherryPickJob>(() => at());
	// What was typed wins over what the server has, until it is saved.
	let edits = $state<Record<string, string>>({});

	async function save(p: string, content: string) {
		await post(at('file'), { path: p, content });
		delete edits[p];
		await job.reload();
	}
	async function take(side: 'ours' | 'theirs', p: string) {
		await post(at(side), { path: p });
		delete edits[p];
		await job.reload();
	}
	async function goOn() {
		for (const [p, content] of Object.entries(edits)) await post(at('file'), { path: p, content });
		edits = {};
		const r = await post<CherryPickResult>(at('continue'));
		if (r.conflict) {
			dialogs.say('The next commit conflicts too.', true);
			return job.reload();
		}
		dialogs.say('Cherry-pick finished and pushed.');
		await open(commits);
	}
	let advice = $state('');
	async function suggest() {
		advice = (await post<{ text?: string }>(at('suggest'))).text ?? '';
	}
</script>

<Page title="Resolve cherry-pick" subtitle={project} inline back={commits}>
	<State of={job}>
		{#snippet children(j)}
			<div class="hrow">
				<Status text={j.status} />
				<span>Picking <span class="mono">{sha7(j.current)}</span> onto <span class="mono">{j.target}</span></span>
			</div>
			<div class="hrow">
				<Btn primary onclick={goOn}>Continue</Btn>
				<Btn onclick={suggest}>Suggest a resolution</Btn>
				<Btn
					danger
					confirm={{ title: 'Stop this cherry-pick?', message: 'Nothing is pushed and your edits here are lost.', ok: 'Stop', danger: true }}
					onclick={async () => {
						await post(at('abort'));
						await open(commits);
					}}>Abort…</Btn
				>
			</div>
			{#if advice}<Section title="Suggestion"><pre>{advice}</pre></Section>{/if}
			{#each j.files ?? [] as f (f.path)}
				<Section title={f.path} padded>
					{#if f.tooBig || f.binary}<p class="sec">{f.binary ? 'Binary file' : 'This file is too large to edit here'}. Keep one side.</p>
					{:else}
						<textarea aria-label="Contents of {f.path}" spellcheck="false" rows="18" bind:value={() => edits[f.path] ?? f.content ?? '', (v) => (edits[f.path] = v)}></textarea>
					{/if}
					<div class="hrow">
						{#if edits[f.path] !== undefined}<Btn primary onclick={() => save(f.path, edits[f.path])}>Save file</Btn>{/if}
						<Btn onclick={() => take('ours', f.path)}>Keep the branch’s version</Btn>
						<Btn onclick={() => take('theirs', f.path)}>Use the commit’s version</Btn>
					</div>
				</Section>
			{:else}
				<Empty icon="check" title="No conflicts left" text="Continue to finish and push." />
			{/each}
		{/snippet}
	</State>
</Page>

<style>
	textarea {
		width: 100%;
		padding: 12px;
		border: 0;
		border-radius: 10px;
		background: var(--fill);
		font-family: var(--mono);
		font-size: 13px;
		line-height: 19px;
		white-space: pre;
		tab-size: 4;
	}
	pre {
		padding: 14px 16px;
		overflow-x: auto;
		font-family: var(--mono);
		font-size: 12px;
		line-height: 18px;
	}
</style>
