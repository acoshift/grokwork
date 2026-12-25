<script lang="ts">
	import { page } from '$app/state';
	import { to } from '#lib/nav.ts';
	import { Btn, Empty, Page } from '#lib/ui/index.ts';
</script>

<Page title={page.status === 404 ? 'Not found' : 'Error'} back="/">
	<Empty icon="warn" title={page.status === 404 ? 'There is no page here' : 'This page could not be shown'} text={page.status === 404 ? '' : page.error?.message}>
		<Btn href={to('/')}>Go to projects</Btn>
	</Empty>
</Page>
