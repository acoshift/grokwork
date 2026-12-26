<script lang="ts">
	import { post } from '#lib/api.ts';
	import { open as go } from '#lib/nav.ts';
	import { Act, Btn, Field, FormSheet } from '#lib/ui/index.ts';
	import { shell } from '#lib/ui/shell.svelte.ts';
	import type { Conf } from './schema';

	// toolbar shows the button as a page action.
	let { toolbar }: { toolbar?: boolean } = $props();
	let open = $state(false);
	let remote = $state('');
	let branch = $state('');
	let typed = $state<string>();
	const fromRemote = $derived((remote.trim().replace(/\/+$/, '').split(/[/:]/).pop() ?? '').replace(/\.git$/, '').replace(/^[.-]+/, ''));
	const name = $derived(typed ?? fromRemote);
	function show() {
		remote = branch = '';
		typed = undefined;
		open = true;
	}
	async function submit() {
		const r = await post<Conf>('/config/project-create', { name: name.trim(), remote: remote.trim(), branch: remote.trim() ? branch.trim() : '' });
		await shell.projects?.reload();
		// Its only member is the person who made it, so adding others comes next.
		await go(`/projects/${encodeURIComponent(String(r.project))}/settings?pane=people`);
	}
</script>

{#if toolbar}<Act icon="projects" label="New project" onclick={show} />{:else}<Btn onclick={show}>New project…</Btn>{/if}
<FormSheet title="New project" ok="Create" disabled={!name.trim()} bind:open {submit}>
	<Field label="Git repository" mono autofocus placeholder="https://github.com/owner/name.git" help="Cloned with the server’s own Git login. Leave it empty to add one later." bind:value={remote} />
	{#if remote.trim()}<Field label="Branch" mono help="Empty uses the repository’s default." bind:value={branch} />{/if}
	<Field label="Name" help="Also the name of its folder on the server." bind:value={() => name, (x) => (typed = x)} />
</FormSheet>
