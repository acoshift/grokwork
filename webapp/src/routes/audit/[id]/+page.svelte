<script lang="ts">
	import { page } from '$app/state';
	import { Page } from '#lib/ui/index.ts';
	import AuditView from '#lib/views/AuditView.svelte';
</script>

<Page title="Audit log" subtitle="Audit log" inline late back="/audit">
	{#key page.params.id}<AuditView id={page.params.id!} />{/key}
</Page>
