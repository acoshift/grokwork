<script lang="ts">
	import { bytes } from '#lib/format.ts';
	import { Btn } from '#lib/ui/index.ts';
	import { attachFiles } from '#lib/ui/files.ts';
	// Files that go along with a form: the picked ones, and a button for more.
	let { files = $bindable([]), bare }: { files?: File[]; /** No button here: one in the page's header calls pick. */ bare?: boolean } = $props();
	let input = $state<HTMLInputElement>();
	export const pick = () => input?.click();
	const add = (list: Iterable<File> | null | undefined) => (files = attachFiles(files, [...(list ?? [])]));

	// Files can also be pasted into the form, or dropped on it, as in a message box.
	function inForm(el: HTMLInputElement) {
		const form = el.form;
		if (!form) return;
		const paste = (ev: ClipboardEvent) => {
			if (!ev.clipboardData?.files.length) return;
			ev.preventDefault();
			add(ev.clipboardData.files);
		};
		const over = (ev: DragEvent) => {
			if (ev.dataTransfer?.types.includes('Files')) ev.preventDefault();
		};
		const drop = (ev: DragEvent) => {
			if (!ev.dataTransfer?.files.length) return;
			ev.preventDefault();
			add(ev.dataTransfer.files);
		};
		form.addEventListener('paste', paste);
		form.addEventListener('dragover', over);
		form.addEventListener('drop', drop);
		return () => {
			form.removeEventListener('paste', paste);
			form.removeEventListener('dragover', over);
			form.removeEventListener('drop', drop);
		};
	}
</script>

<input
	bind:this={input}
	{@attach inForm}
	type="file"
	multiple
	hidden
	aria-label="Attach files"
	onchange={(ev) => {
		add(ev.currentTarget.files);
		ev.currentTarget.value = '';
	}}
/>
{#if !bare || files.length}
	<div class="hrow">
		{#if !bare}<Btn icon="clip" onclick={pick}>Attach files</Btn>{/if}
		{#each files as f, i (f.name + i)}
			<Btn icon="close" onclick={() => (files = files.toSpliced(i, 1))}><span class="sr">Remove </span><span class="trunc">{f.name}</span>, {bytes(f.size)}</Btn>
		{/each}
	</div>
{/if}

<style>
	.hrow > :global(.btn) {
		max-width: 100%;
	}
</style>
