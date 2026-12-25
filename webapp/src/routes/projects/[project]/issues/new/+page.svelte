<script lang="ts">
	import { page } from '$app/state';
	import { path, post } from '#lib/api.ts';
	import { open, param } from '#lib/nav.ts';
	import { Btn, Field, Page, Section } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { repoParam } from '#lib/views/repo.ts';

	const project = $derived(page.params.project!);
	let title = $state('');
	let body = $state('');
	let kind = $state('bug');
	let busy = $state(false);
	async function submit(ev: SubmitEvent) {
		ev.preventDefault();
		if (busy || !title.trim()) return;
		busy = true;
		await act(async () => {
			const r = await post<{ number?: number }>(path('projects', project, 'issues'), { title: title.trim(), body, kind, ...repoParam() });
			await open(r.number ? path('projects', project, 'issues', r.number) : path('projects', project, 'issues'), { repo: param('repo') });
		});
		busy = false;
	}
</script>

<Page title="New issue" subtitle={project} back={path('projects', project, 'issues')}>
	<form onsubmit={submit}>
		<Section padded foot="Filed on GitHub as the server’s GitHub account.">
			<Field label="Kind" bind:value={kind} options={[{ value: 'bug', label: 'Bug' }, { value: 'feature', label: 'Feature' }]} />
			<Field label="Title" bind:value={title} autofocus />
			<Field label="Description" rows={10} bind:value={body} />
			<div class="hrow end"><Btn primary type="submit" {busy} disabled={!title.trim()}>File issue</Btn></div>
		</Section>
	</form>
</Page>

<style>
	form {
		width: 100%;
		max-width: 640px;
	}
	.end {
		justify-content: flex-end;
	}
</style>
