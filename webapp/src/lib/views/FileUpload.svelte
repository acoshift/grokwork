<script lang="ts">
	import { Act } from '#lib/ui/index.ts';
	// The button that picks files to upload, in a page's header.
	let { busy = false, onfiles }: { busy?: boolean; onfiles: (files: File[]) => void } = $props();
	let input: HTMLInputElement;
</script>

<Act icon={busy ? 'clock' : 'plus'} label={busy ? 'Uploading…' : 'Upload'} primary onclick={() => busy || input.click()} />
<input bind:this={input} type="file" multiple hidden onchange={(ev) => (onfiles([...(ev.currentTarget.files ?? [])]), (ev.currentTarget.value = ''))} />
