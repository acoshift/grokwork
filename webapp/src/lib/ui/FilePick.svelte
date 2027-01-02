<script lang="ts">
	import { device } from '#lib/device.svelte.ts';
	import { dialogs } from './dialogs.svelte';
	import { attachFiles, canPastePhoto, copiedPhoto, pastedFiles, readable } from './files';
	import Menu from './Menu.svelte';
	// Every way to attach a file, without a button: the message box and the forms have their
	// own, which calls open.
	let { files = $bindable() }: { files: File[] } = $props();
	let input = $state<HTMLInputElement>()!;
	let menu = $state<Menu>();
	const both = $derived(!device.mac && canPastePhoto());

	export async function add(list: Iterable<File> | null | undefined) {
		const more = await readable([...(list ?? [])]);
		if (more.length) files = attachFiles(files, more);
	}
	/** Call it in the click itself, with the button that was pressed. */
	export function open(from: Element) {
		if (both) menu?.showAt(from);
		else input.click();
	}
	export function paste(ev: ClipboardEvent) {
		const got = pastedFiles(ev.clipboardData);
		if (!got.length) return;
		ev.preventDefault();
		void add(got);
	}
	async function pastePhoto() {
		try {
			await add(await copiedPhoto());
		} catch (err) {
			dialogs.say((err as Error).message, true);
		}
	}
</script>

<input
	bind:this={input}
	type="file"
	multiple
	hidden
	aria-label="Attach files"
	onchange={(ev) => {
		void add(ev.currentTarget.files);
		ev.currentTarget.value = '';
	}}
/>
{#if both}
	<Menu
		bind:this={menu}
		bare
		label="Attach files"
		items={[
			{ label: 'Paste photo', icon: 'image', onclick: pastePhoto },
			{ label: 'Choose a file or photo', icon: 'clip', onclick: () => input.click() }
		]}
	/>
{/if}
