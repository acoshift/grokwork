<script lang="ts">
	import { page } from '$app/state';
	import ActionRunView from '#lib/views/ActionRunView.svelte';
	import { repoParam } from '#lib/views/repo.ts';
</script>

{#key page.url.href}<ActionRunView project={page.params.project!} id={page.params.id!} {...repoParam()} />{/key}
