<script module lang="ts">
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
		/** The value is in minutes here and milliseconds on the server. */
		minutes?: boolean;
		/** Several of options: sends a list. */
		many?: boolean;
		/** Hidden while typed, and sent exactly as typed. */
		secret?: boolean;
		/** For a secret that can have several lines. */
		rows?: number;
		placeholder?: string;
	}
	export interface AskSpec {
		title: string;
		ok?: string;
		note?: string;
		action: string;
		asks: Ask[];
		extra?: Conf;
		saved: (r: Conf) => Promise<unknown>;
	}
</script>

<script lang="ts">
	import { untrack } from 'svelte';
	import { post } from '#lib/api.ts';
	import { Field, FormSheet, Toggle } from '#lib/ui/index.ts';

	// Asks for a few values and posts them. It is open while there is a spec.
	let { spec = $bindable() }: { spec?: AskSpec } = $props();
	// What was asked last, so that the sheet keeps its text while it closes.
	let last = $state.raw<AskSpec>();
	let v = $state<Record<string, string>>({});
	$effect.pre(() => {
		if (!spec) return;
		last = spec;
		const asks = spec.asks;
		untrack(() => (v = Object.fromEntries(asks.map((a) => [a.key, a.value ?? '']))));
	});
	const asks = $derived(last?.asks ?? []);
	const ready = $derived(asks.every((a) => a.optional || a.toggle || v[a.key]?.trim()));
	async function submit() {
		if (!last) return;
		const body: Conf = { ...last.extra };
		for (const a of asks) {
			if (a.secret) {
				body[a.key] = v[a.key] ?? '';
				continue;
			}
			const t = (v[a.key] ?? '').trim();
			if (a.number && t && !(Number(t) >= 0)) throw new Error(`${a.label} must be a number.`);
			body[a.key] = a.toggle ? t === 'true' : a.number ? (t ? Number(t) * (a.minutes ? 60_000 : 1) : 0) : a.lines || a.many ? t.split('\n').map((x) => x.trim()).filter(Boolean) : t;
		}
		await last.saved(await post<Conf>('/config/' + last.action, body));
	}
</script>

<FormSheet title={last?.title ?? ''} ok={last?.ok ?? 'Add'} note={last?.note} disabled={!ready} bind:open={() => !!spec, (on) => { if (!on) spec = undefined; }} {submit}>
	{#each asks as a, i (a.key)}
		{#if a.toggle}<Toggle label={a.label} help={a.help} bind:checked={() => v[a.key] === 'true', (x) => (v[a.key] = String(x))} />
		{:else if a.many}
			<div class="many" role="group" aria-label={a.label}>
				<strong>{a.label}</strong>
				{#each a.options ?? [] as o (o.value)}
					<Toggle
						label={o.label}
						bind:checked={
							() => (v[a.key] ?? '').split('\n').includes(o.value),
							(on) => (v[a.key] = [...(v[a.key] ?? '').split('\n').filter((x) => x && x !== o.value), ...(on ? [o.value] : [])].join('\n'))
						}
					/>
				{/each}
			</div>
		{:else}<Field placeholder={a.placeholder} label={a.label} help={a.help} mono={a.mono} rows={a.rows ?? (a.lines ? 4 : 0)} options={a.options} autofocus={i === 0} type={a.secret ? 'password' : a.number ? 'number' : 'text'} bind:value={() => v[a.key] ?? '', (x) => (v[a.key] = x)} />{/if}
	{/each}
</FormSheet>

<style>
	.many {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	strong {
		font-size: var(--sub);
		font-weight: 600;
	}
</style>
