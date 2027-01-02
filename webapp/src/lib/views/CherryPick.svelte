<script lang="ts">
	import { path, post } from '#lib/api.ts';
	import { me } from '#lib/me.svelte.ts';
	import { open, to } from '#lib/nav.ts';
	import { label, plural, sha7 } from '#lib/format.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { CherryPickJob, CherryPickResult, CommitRow } from '#lib/types.ts';
	import { Btn, Empty, Menu, Page, Row, Section, State } from '#lib/ui/index.ts';
	import { dialogs } from '#lib/ui/dialogs.svelte.ts';

	let { project, id }: { project: string; id: string } = $props();
	const at = (...rest: string[]) => path('projects', project, 'cherrypick', id, ...rest);
	const commits = $derived(path('projects', project, 'commits'));
	const job = new Resource<CherryPickJob>(() => at());
	const stuck = $derived(job.data?.status === 'conflict');
	const mayEdit = $derived(stuck && me.canPick(project));
	const commit = new Resource<CommitRow>(() => (job.data?.current ? path('projects', project, 'commits', job.data.current) : null));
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
		dialogs.say(r.noop ? 'The branch already had these changes. Nothing was pushed.' : 'Cherry-pick finished and pushed.');
		await open(commits);
	}
	let advice = $state('');
	async function suggest() {
		advice = (await post<{ text?: string }>(at('suggest'))).text ?? '';
		// It writes its answer into the files.
		edits = {};
		await job.reload();
	}
</script>

{#snippet main()}
	<Btn primary confirm={{ title: 'Continue the cherry-pick?', message: `The files as they are here are committed and pushed to ${job.data?.target}.`, ok: 'Continue' }} onclick={goOn}>Continue…</Btn>
	<Btn
		confirm={Object.keys(edits).length ? { title: 'Replace what you typed?', message: 'The suggestion writes to these files. Text you did not save is lost.', ok: 'Suggest' } : undefined}
		onclick={suggest}>Suggest a fix</Btn
	>
{/snippet}
{#snippet actions()}
	{#if me.canPick(project) && (stuck || job.data?.status === 'failed')}
		<Menu
			items={[
				{
					label: 'Stop this cherry-pick…',
					icon: 'stop',
					danger: true,
					confirm: { title: 'Stop this cherry-pick?', message: 'Nothing is pushed and your edits here are lost.', ok: 'Stop', danger: true },
					onclick: async () => {
						await post(at('abort'));
						await open(commits);
					}
				}
			]}
		/>
	{/if}
{/snippet}

<Page title="Cherry-pick" subtitle={job.data?.target ? `${project}, into ${job.data.target}` : project} back={commits} {actions} main={mayEdit ? main : undefined}>
	<State of={job}>
		{#snippet children(j)}
			<Section title="Commits" foot="{plural(j.picked, 'commit')} applied, {j.remaining ?? 0} to go.">
				{#if j.current}<Row title={commit.data?.subject || sha7(j.current)} status={stuck ? (j.files?.length ? `Conflict in ${plural(j.files.length, 'file')}` : 'No conflicts left') : label(j.status)} tone={stuck ? (j.files?.length ? 'bad' : 'good') : undefined} sub={sha7(j.current)} href={to(path('projects', project, 'commits', j.current))} />
				{:else}<Row title="Onto {j.target}" status={label(j.status)} />{/if}
			</Section>
			{#if j.error}<p class="del">{j.error}</p>{/if}
			{#if !me.canPick(project)}<p class="sec">Only people who can ship in this project can resolve this.</p>{/if}
			{#if advice}<Section title="Suggestion"><p class="advice">{advice}</p></Section>{/if}
			{#each j.files ?? [] as f (f.path)}
				<Section title="Conflict" padded>
					<p class="mono name">{f.path}</p>
					{#if f.tooBig || f.binary}<p class="sec">{f.binary ? 'Binary file' : 'This file is too large to edit here'}. Keep one side.</p>
					{:else}
						<textarea aria-label="Contents of {f.path}" spellcheck="false" rows="16" readonly={!mayEdit} bind:value={() => edits[f.path] ?? f.content ?? '', (v) => (edits[f.path] = v)}></textarea>
					{/if}
					{#if mayEdit}<div class="hrow">
						{#if edits[f.path] !== undefined}<Btn primary onclick={() => save(f.path, edits[f.path])}>Save file</Btn>{/if}
						<Btn onclick={() => take('ours', f.path)}>Keep the branch’s version</Btn>
						<Btn onclick={() => take('theirs', f.path)}>Use the commit’s version</Btn>
					</div>{/if}
				</Section>
			{:else}
				{#if stuck}<Empty icon="check" title="No conflicts left" text="Continue to finish and push." />{/if}
			{/each}
		{/snippet}
	</State>
</Page>

<style>
	textarea {
		width: 100%;
		padding: 14px 16px;
		border: 0;
		border-radius: 18px;
		background: var(--fill);
		font-family: var(--mono);
		/* iOS zooms in on a field with smaller text. */
		font-size: 16px;
		line-height: 22px;
		white-space: pre;
		tab-size: 4;
	}
	:global([data-ui='mac']) textarea {
		font-size: 12px;
		line-height: 18px;
	}
	.name {
		font-weight: 600;
		overflow-wrap: anywhere;
	}
	.advice {
		max-width: 76ch;
		padding-right: var(--bleed);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
</style>
