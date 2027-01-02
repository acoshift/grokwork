<script lang="ts">
	import Icon from './Icon.svelte';
	import { kindOf } from './quick/kind';
	// A small picture of a file that is not sent yet, or an icon. Its bytes say what it is,
	// and only these formats get an address: an SVG, for one, could hold anything.
	const SHOWN = /^image\/(png|jpeg|gif|webp)$/;
	let { file }: { file: File } = $props();
	let src = $state('');
	$effect(() => {
		let gone = false;
		let url = '';
		void kindOf(file.name, file).then(
			(k) => {
				if (gone || k.is !== 'image' || !SHOWN.test(k.type)) return;
				src = url = URL.createObjectURL(new Blob([file], { type: k.type }));
			},
			() => {} // A file that cannot be read fails when it is sent, and that says so.
		);
		return () => {
			gone = true;
			URL.revokeObjectURL(url);
			src = '';
		};
	});
</script>

<span class="thumb">{#if src}<img {src} alt="" onerror={() => (src = '')} />{:else}<Icon name="file" size={17} />{/if}</span>

<style>
	.thumb {
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
		width: 34px;
		height: 34px;
	}
	img {
		width: 100%;
		height: 100%;
		border-radius: 9px;
		object-fit: cover;
	}
	:global([data-ui='mac']) .thumb {
		width: 24px;
		height: 24px;
	}
	:global([data-ui='mac']) img {
		border-radius: 7px;
	}
</style>
