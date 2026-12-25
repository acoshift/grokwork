<script lang="ts">
	import { post } from '#lib/api.ts';
	import { Btn } from '#lib/ui/index.ts';
	import type { Conf } from './schema';
	let { what, action, body, message, saved }: { what: string; action: string; body: Conf; message?: string; saved: () => Promise<unknown> } = $props();
</script>

<Btn
	plain
	icon="trash"
	label="Remove {what}"
	confirm={{ title: `Remove ${what}?`, message, ok: 'Remove', danger: true }}
	onclick={async () => {
		await post('/config/' + action, body);
		await saved();
	}}
/>
