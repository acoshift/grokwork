<script lang="ts">
	import { path } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ProjectOverview } from '#lib/types.ts';
	import { Btn, Field, Page, Section } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { encodeAll, pickFiles } from '#lib/ui/files.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import ModelField from './ModelField.svelte';
	import { start } from './start';

	let { project: given = '' }: { project?: string } = $props();
	// An inactive project is not offered here, but its own page can still start one.
	const inactive = $derived(new Set(shell.projects?.data?.projects.filter((p) => p.inactive).map((p) => p.name)));
	const startable = $derived((me.who?.projects ?? []).filter((p) => me.canStart(p) && !inactive.has(p)));
	let picked = $state('');
	const project = $derived(given || (startable.includes(picked) ? picked : startable[0]) || '');

	const overview = new Resource<ProjectOverview>(() => (project ? path('projects', project) : null));
	const HELP: Record<string, string> = {
		fix: 'Changes code and opens a pull request.',
		investigate: 'Reads and reports. Changes nothing.',
		explain: 'Answers from the code. Changes nothing.',
		plan: 'Writes a plan as a GitHub issue.',
		operate: 'Runs safe operations. Changes no code.'
	};
	const NAMES: Record<string, string> = { fix: 'Fix', investigate: 'Investigate', explain: 'Explain', plan: 'Plan', operate: 'Operate' };
	// Someone who can’t ship is offered only the modes that change nothing.
	const modes = $derived(me.canStartFix(project) ? ['', 'fix', 'investigate', 'explain', 'plan', 'operate'] : ['investigate', 'explain']);
	let chosen = $state<string>();
	const mode = $derived(chosen !== undefined && modes.includes(chosen) ? chosen : modes[0]);
	const std = $derived(overview.data?.defaultMode ?? '');

	let name = $state('');
	let prompt = $state(param('prompt'));
	let model = $state('');
	let files = $state.raw<File[]>([]);
	let busy = $state(false);

	async function submit(ev: SubmitEvent) {
		ev.preventDefault();
		if (busy || !prompt.trim()) return;
		busy = true;
		await act(async () =>
			start(path('projects', project, 'sessions'), {
				prompt: prompt.trim(),
				...(name.trim() ? { title: name.trim() } : {}),
				...(mode ? { mode } : {}),
				...(model ? { model } : {}),
				...(files.length ? { attachments: await encodeAll(files) } : {})
			})
		);
		busy = false;
	}
</script>

<Page title="New session" subtitle={given} back={given ? path('projects', given) : '/'}>
	<form onsubmit={submit}>
		<Section padded>
			{#if !given}<Field label="Project" bind:value={() => project, (v) => ((picked = v), (model = ''))} options={startable} />{/if}
			<Field
				label="Mode"
				bind:value={() => mode, (v) => (chosen = v)}
				options={modes.map((m) => ({ value: m, label: m ? NAMES[m] : `Project default${NAMES[std] ? ` (${NAMES[std]})` : ''}` }))}
				help={HELP[mode || std]}
			/>
			{#if project}{#key project}<ModelField {project} bind:value={model} />{/key}{/if}
			<Field label="Task" {project} rows={8} placeholder="What should be done?" bind:value={prompt} autofocus />
			<Field label="Title" placeholder="Optional. Made from the task when empty" bind:value={name} />
			<div class="hrow">
				<label class="attach">
					Attach files
					<input type="file" multiple class="sr" onchange={(ev) => ((files = pickFiles(files, [...(ev.currentTarget.files ?? [])])), (ev.currentTarget.value = ''))} />
				</label>
				{#each files as f, i (f.name + i)}
					<Btn icon="close" onclick={() => (files = files.toSpliced(i, 1))}>{f.name}, {bytes(f.size)}</Btn>
				{/each}
			</div>
			<div class="hrow end"><Btn primary type="submit" {busy} disabled={!prompt.trim() || !project}>Start session</Btn></div>
		</Section>
	</form>
</Page>

<style>
	form {
		width: 100%;
		max-width: 640px;
	}
	.attach {
		position: relative;
		padding: 4px 0;
		color: var(--blue);
		cursor: pointer;
	}
	.attach:focus-within {
		outline: 3px solid color-mix(in srgb, var(--blue) 65%, transparent);
		border-radius: 6px;
	}
	.end {
		justify-content: flex-end;
	}
</style>
