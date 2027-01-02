<script lang="ts">
	import { bytes } from '#lib/format.ts';
	import { Btn } from '#lib/ui/index.ts';
	import { pickFiles } from '#lib/ui/files.ts';
	// Files that go along with a form: the picked ones, and a button for more.
	let { files = $bindable([]), bare }: { files?: File[]; /** No button here: one in the page's header calls pick. */ bare?: boolean } = $props();
	let input = $state<HTMLInputElement>();
	export const pick = () => input?.click();
</script>

<input
	bind:this={input}
	type="file"
	multiple
	hidden
	aria-label="Attach files"
	onchange={(ev) => {
		files = pickFiles(files, [...(ev.currentTarget.files ?? [])]);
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
