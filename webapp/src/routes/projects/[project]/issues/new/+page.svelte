<script lang="ts">
	import { page } from '$app/state';
	import { path, post } from '#lib/api.ts';
	import { open } from '#lib/nav.ts';
	import { Btn, Field, Page, Section } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { Resource } from '#lib/query.svelte.ts';
	import type { ProjectOverview } from '#lib/types.ts';
	import { repoParam, repoSlug } from '#lib/views/repo.ts';

	const project = $derived(page.params.project!);
	const overview = new Resource<ProjectOverview>(() => path('projects', project));
	const repos = $derived((overview.data?.githubRepos ?? []).map((r) => `${r.owner}/${r.repo}`));
	const asked = $derived(repoParam());
	let picked = $state('');
	const repo = $derived(picked || repoSlug(asked.owner, asked.repo) || repos[0]);
	let title = $state('');
	let body = $state('');
	let kind = $state('bug');
	let busy = $state(false);
	async function submit(ev: SubmitEvent) {
		ev.preventDefault();
		if (busy || !title.trim()) return;
		busy = true;
		await act(async () => {
			const r = await post<{ number?: number }>(path('projects', project, 'issues'), { title: title.trim(), body, kind, ...(repo ? { owner: repo.split('/')[0], repo: repo.split('/')[1] } : {}) });
			await open(r.number ? path('projects', project, 'issues', r.number) : path('projects', project, 'issues'), { repo });
		});
		busy = false;
	}
</script>

<Page title="New issue" subtitle={project} back={path('projects', project, 'issues')}>
	<form onsubmit={submit}>
		<Section padded foot={`Filed ${repo ? `in ${repo}` : 'on GitHub'} as the server’s GitHub account.`}>
			<Field label="Kind" bind:value={kind} options={[{ value: 'bug', label: 'Bug' }, { value: 'feature', label: 'Feature' }]} />
			{#if repos.length > 1}<Field label="Repository" bind:value={() => repo ?? '', (v) => (picked = v)} options={repos} />{/if}
			<Field label="Title" bind:value={title} autofocus />
			<Field label="Description" rows={10} bind:value={body} />
			<p class="sec small">A problem a customer reported belongs in a <a href={path('projects', project, 'cases', 'new')}>case</a>.</p>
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
