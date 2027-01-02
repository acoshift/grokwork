<script lang="ts">
	import { keepKeys } from '#lib/ui/keys.ts';
	import { Btn, FileChips, FilePick } from '#lib/ui/index.ts';
	// Files that go along with a form: the picked ones, and a button for more.
	let { files = $bindable([]), bare }: { files?: File[]; /** No button here: one in the page's header calls pick. */ bare?: boolean } = $props();
	let picker = $state<FilePick>();
	let button = $state<HTMLElement>();
	let row = $state<HTMLElement>();
	// What was added can be under the button at the bottom of a phone's page.
	let had = 0;
	$effect(() => {
		if (files.length > had) row?.scrollIntoView({ block: 'nearest' });
		had = files.length;
	});
	/** Opens what attaches a file, at the button that was pressed. */
	export const pick = (from: Element) => picker?.open(from);

	// Files can also be pasted into the form, or dropped on it, as in a message box.
	function inForm(el: HTMLElement) {
		const form = el.closest('form');
		if (!form) return;
		const paste = (ev: ClipboardEvent) => picker?.paste(ev);
		const over = (ev: DragEvent) => {
			if (ev.dataTransfer?.types.includes('Files')) ev.preventDefault();
		};
		const drop = (ev: DragEvent) => {
			if (!ev.dataTransfer?.files.length) return;
			ev.preventDefault();
			void picker?.add(ev.dataTransfer.files);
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

<span hidden {@attach inForm}></span>
<FilePick bind:this={picker} bind:files />
{#if !bare || files.length}
	<div class="hrow" bind:this={row}>
		{#if !bare}<span bind:this={button} {@attach keepKeys}><Btn icon="clip" onclick={() => pick(button!)}>Attach files</Btn></span>{/if}
		<FileChips bind:files />
	</div>
{/if}

<style>
	.hrow {
		scroll-margin-bottom: 110px;
	}
</style>
