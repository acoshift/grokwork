<script lang="ts">
	import { page } from '$app/state';
	import { path, post } from '#lib/api.ts';
	import { bytes } from '#lib/format.ts';
	import { open, sessionPath } from '#lib/nav.ts';
	import { Btn, Field, Page, Section } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { encodeAll, pickFiles } from '#lib/ui/files.ts';

	const project = $derived(page.params.project!);
	let title = $state('');
	let notes = $state('');
	let severity = $state('medium');
	let customerRef = $state('');
	let files = $state.raw<File[]>([]);
	let busy = $state(false);
	async function submit(ev: SubmitEvent) {
		ev.preventDefault();
		if (busy || !title.trim()) return;
		busy = true;
		await act(async () => {
			const r = await post<{ sessionId?: string }>(path('projects', project, 'cases'), {
				title: title.trim(),
				notes: notes.trim(),
				severity,
				customerRef: customerRef.trim(),
				...(files.length ? { attachments: await encodeAll(files) } : {})
			});
			await open(r.sessionId ? sessionPath(r.sessionId) : path('projects', project, 'cases'));
		});
		busy = false;
	}
</script>

<Page title="New case" subtitle={project} back={path('projects', project, 'cases')}>
	<form onsubmit={submit}>
		<Section padded>
			<Field label="Title" bind:value={title} autofocus />
			<Field label="Severity" bind:value={severity} options={[{ value: '', label: 'Not set' }, { value: 'critical', label: 'Critical' }, { value: 'high', label: 'High' }, { value: 'medium', label: 'Medium' }, { value: 'low', label: 'Low' }]} />
			<Field label="Customer reference" placeholder="Ticket number in their system" bind:value={customerRef} />
			<Field label="What happened" rows={7} bind:value={notes} />
			<div class="hrow">
				<label class="attach">Attach files<input type="file" multiple class="sr" onchange={(ev) => ((files = pickFiles(files, [...(ev.currentTarget.files ?? [])])), (ev.currentTarget.value = ''))} /></label>
				{#each files as f, i (f.name + i)}<Btn icon="close" onclick={() => (files = files.toSpliced(i, 1))}>{f.name}, {bytes(f.size)}</Btn>{/each}
			</div>
			<div class="hrow end"><Btn primary type="submit" {busy} disabled={!title.trim()}>File case</Btn></div>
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
		color: var(--blue);
		cursor: pointer;
	}
	.attach:focus-within {
		outline: 3px solid var(--blue);
		border-radius: 6px;
	}
	.end {
		justify-content: flex-end;
	}
</style>
