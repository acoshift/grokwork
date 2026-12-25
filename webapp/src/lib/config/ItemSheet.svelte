<script lang="ts">
	import { post } from '#lib/api.ts';
	import { Btn, Field, FormSheet, Toggle } from '#lib/ui/index.ts';
	import type { Conf } from './schema';

	export interface Ask {
		key: string;
		label: string;
		options?: { value: string; label: string }[];
		value?: string;
		toggle?: boolean;
		lines?: boolean;
		optional?: boolean;
		mono?: boolean;
		help?: string;
		number?: boolean;
	}
	// A button that asks for a few values and posts them.
	let { label, title, ok = 'Add', action, asks, extra, saved }: { label: string; title: string; ok?: string; action: string; asks: Ask[]; extra?: Conf; saved: (r: Conf) => Promise<unknown> } = $props();
	let open = $state(false);
	let v = $state<Record<string, string>>({});
	const ready = $derived(asks.every((a) => a.optional || a.toggle || v[a.key]?.trim()));
	function show() {
		v = Object.fromEntries(asks.map((a) => [a.key, a.value ?? '']));
		open = true;
	}
	async function submit() {
		const body: Conf = { ...extra };
		for (const a of asks) {
			const t = (v[a.key] ?? '').trim();
			if (a.number && t && !(Number(t) >= 0)) throw new Error(`${a.label} must be a number.`);
			body[a.key] = a.toggle ? t === 'true' : a.number ? (t ? Number(t) : 0) : a.lines ? t.split('\n').map((x) => x.trim()).filter(Boolean) : t;
		}
		await saved(await post<Conf>('/config/' + action, body));
	}
</script>

<Btn onclick={show}>{label}</Btn>
<FormSheet {title} {ok} disabled={!ready} bind:open {submit}>
	{#each asks as a, i (a.key)}
		{#if a.toggle}<Toggle label={a.label} help={a.help} bind:checked={() => v[a.key] === 'true', (x) => (v[a.key] = String(x))} />
		{:else}<Field label={a.label} help={a.help} mono={a.mono} rows={a.lines ? 4 : 0} options={a.options} autofocus={i === 0} type={a.number ? 'number' : 'text'} bind:value={() => v[a.key] ?? '', (x) => (v[a.key] = x)} />{/if}
	{/each}
</FormSheet>
