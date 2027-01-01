<script lang="ts">
	import { post } from '#lib/api.ts';
	import { Btn, Field, FormSheet, Toggle } from '#lib/ui/index.ts';
	import type { IconName } from '#lib/ui/icons.ts';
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
	// A button that asks for a few values and posts them.
	let { label, title, ok = 'Add', action, asks, extra, saved, icon }: { icon?: IconName; label: string; title: string; ok?: string; action: string; asks: Ask[]; extra?: Conf; saved: (r: Conf) => Promise<unknown> } = $props();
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
			if (a.secret) {
				body[a.key] = v[a.key] ?? '';
				continue;
			}
			const t = (v[a.key] ?? '').trim();
			if (a.number && t && !(Number(t) >= 0)) throw new Error(`${a.label} must be a number.`);
			body[a.key] = a.toggle ? t === 'true' : a.number ? (t ? Number(t) * (a.minutes ? 60_000 : 1) : 0) : a.lines || a.many ? t.split('\n').map((x) => x.trim()).filter(Boolean) : t;
		}
		await saved(await post<Conf>('/config/' + action, body));
	}
</script>

{#if icon}<Btn plain {icon} {label} onclick={show} />{:else}<Btn onclick={show}>{label}</Btn>{/if}
<FormSheet {title} {ok} disabled={!ready} bind:open {submit}>
	{#each asks as a, i (a.key)}
		{#if a.toggle}<Toggle label={a.label} help={a.help} bind:checked={() => v[a.key] === 'true', (x) => (v[a.key] = String(x))} />
		{:else if a.many}
			<div class="many" role="group" aria-label={a.label}>
				<span class="sec small">{a.label}</span>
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
</style>
