<script lang="ts">
	import { path } from '#lib/api.ts';
	import { device } from '#lib/device.svelte.ts';
	import { me } from '#lib/me.svelte.ts';
	import { param } from '#lib/nav.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ProjectOverview } from '#lib/types.ts';
	import { Act, Btn, Field, Page } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { encodeAll } from '#lib/ui/files.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import Attach from './Attach.svelte';
	import Choices from './Choices.svelte';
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
		fix: 'Change code and open a pull request',
		investigate: 'Find out why, change nothing',
		explain: 'Answer in plain words, change nothing',
		plan: 'Write the steps as a GitHub issue first',
		operate: 'Deploys, storage, and checks, without changing code'
	};
	const NAMES: Record<string, string> = { fix: 'Fix', investigate: 'Investigate', explain: 'Explain', plan: 'Plan', operate: 'Operate' };
	// Someone who can’t ship is offered only the modes that change nothing.
	const modes = $derived(me.canStartFix(project) ? ['', 'fix', 'investigate', 'explain', 'plan', 'operate'] : ['investigate', 'explain']);
	let chosen = $state<string>();
	const mode = $derived(chosen !== undefined && modes.includes(chosen) ? chosen : modes[0]);
	// Nothing set means fix.
	const std = $derived(overview.data && (overview.data.defaultMode || 'fix'));

	let name = $state('');
	let prompt = $state(param('prompt'));
	let model = $state('');
	let files = $state.raw<File[]>([]);
	let busy = $state(false);
	let attach = $state<Attach>();
	const id = $props.id();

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

<Page title="New session" subtitle={given ? `In ${given}` : undefined} back={given ? path('projects', given) : '/'}>
	{#snippet actions()}<Act icon="clip" label="Attach files" onclick={(ev) => attach?.pick(ev.currentTarget as Element)} />{/snippet}
	{#snippet main()}<Btn primary type="submit" form={id} {busy} disabled={!prompt.trim() || !project}>Start session</Btn>{/snippet}
	<form {id} class="stack" onsubmit={submit}>
		{#if !given}<Field label="Project" bind:value={() => project, (v) => ((picked = v), (model = ''))} options={startable} />{/if}
		<Field label="What should be done?" {project} rows={8} placeholder={device.phone ? 'Type # for a pull request, @ for a file, / for a skill' : 'Type # for a pull request or an issue, @ for a file, and / for a skill'} bind:value={prompt} autofocus />
		<Attach bind:this={attach} bind:files bare />
		<Choices
			label="How"
			bind:value={() => mode, (v) => (chosen = v)}
			options={modes.map((m) => (m ? { value: m, label: NAMES[m], help: HELP[m] } : { value: m, label: 'As usual in this project', help: std && NAMES[std] ? `${NAMES[std]}: ${HELP[std].charAt(0).toLowerCase()}${HELP[std].slice(1)}` : undefined }))}
		/>
		{#if project}{#key project}<ModelField {project} bind:value={model} />{/key}{/if}
		<Field label="Title" placeholder="Made from the task when empty" bind:value={name} />
	</form>
</Page>

<style>
	form {
		width: 100%;
		max-width: 640px;
	}
</style>
