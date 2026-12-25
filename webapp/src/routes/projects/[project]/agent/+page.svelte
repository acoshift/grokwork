<script lang="ts">
	import { page } from '$app/state';
	import AgentChat from '#lib/views/AgentChat.svelte';
</script>

{#key page.params.project}<AgentChat project={page.params.project!} />{/key}
