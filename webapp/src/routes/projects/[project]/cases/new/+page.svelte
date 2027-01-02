<script lang="ts">
	import { page } from '$app/state';
	import { path, post } from '#lib/api.ts';
	import { open, sessionPath } from '#lib/nav.ts';
	import { Btn, Field, Page, Segmented } from '#lib/ui/index.ts';
	import { act } from '#lib/ui/dialogs.svelte.ts';
	import { encodeAll } from '#lib/ui/files.ts';
	import Attach from '#lib/views/Attach.svelte';

	const project = $derived(page.params.project!);
	let title = $state('');
	let notes = $state('');
	let severity = $state('medium');
	let customerRef = $state('');
	let files = $state.raw<File[]>([]);
	let busy = $state(false);
	const id = $props.id();
	const SEVERITY = [
		{ value: '', label: 'Not set' },
		{ value: 'low', label: 'Low' },
		{ value: 'medium', label: 'Medium' },
		{ value: 'high', label: 'High' },
		{ value: 'critical', label: 'Critical' }
	];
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

<Page title="New case" subtitle="In {project}" back={path('projects', project, 'cases')}>
	{#snippet main()}<Btn primary type="submit" form={id} {busy} disabled={!title.trim()}>File case</Btn>{/snippet}
	<form {id} class="stack" onsubmit={submit}>
		<Field label="Title" placeholder="What does the customer see?" bind:value={title} autofocus />
		<div class="bad">
			<p aria-hidden="true">How bad is it?</p>
			<Segmented label="How bad is it?" options={SEVERITY} value={severity} onpick={(v) => (severity = v)} />
		</div>
		<Field label="Customer reference" placeholder="Their ticket, for example ZD-4821" bind:value={customerRef} />
		<Field label="What happened" rows={7} placeholder="Steps, time, and the customer’s own words" bind:value={notes} />
		<Attach bind:files />
	</form>
</Page>

<style>
	form {
		width: 100%;
		max-width: 640px;
	}
	.bad {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.bad p {
		font-size: 15px;
		line-height: 20px;
		font-weight: 600;
	}
	/* Five of them have to fit on a phone. */
	.bad :global(.seg button) {
		padding: 0 5px;
	}
	:global([data-ui='mac']) .bad p {
		font-size: 14px;
	}
</style>
