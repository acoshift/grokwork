<script lang="ts">
	import { page } from '$app/state';
	import { Empty } from '#lib/ui/index.ts';
	import SessionsFrame from '#lib/views/SessionsFrame.svelte';
</script>

<SessionsFrame project={page.params.project}>
	<Empty icon="sessions" title="No session selected" text="Pick one from the list to read it here." />
</SessionsFrame>
