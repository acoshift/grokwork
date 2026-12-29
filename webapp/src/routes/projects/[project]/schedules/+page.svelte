<script lang="ts">
	import { page } from '$app/state';
	import ScheduleBoard from '#lib/views/ScheduleBoard.svelte';
</script>

{#key page.params.project}<ScheduleBoard project={page.params.project!} />{/key}
