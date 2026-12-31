<script lang="ts">
	import { untrack } from 'svelte';
	import { post } from '#lib/api.ts';
	import { Btn, Field, Section, Toggle } from '#lib/ui/index.ts';
	import { act, dialogs } from '#lib/ui/dialogs.svelte.ts';
	import type { Conf, FieldSpec, FormSpec } from './schema';

	interface Props {
		form: FormSpec;
		conf: Conf;
		project?: string;
		models?: { group: string; options: { value: string; label: string }[] }[];
		saved: () => Promise<unknown>;
	}
	let { form, conf, project, models = [], saved }: Props = $props();

	type Values = Record<string, string | boolean>;
	const stored = $derived.by(() => {
		const out: Values = {};
		for (const f of form.fields) {
			const raw = f.from ? f.from(conf) : conf[f.key];
			if (f.type === 'toggle') out[f.key] = !!raw;
			else if (f.type === 'secret') out[f.key] = '';
			else if (Array.isArray(raw)) out[f.key] = raw.join('\n');
			else if (f.minutes) out[f.key] = raw ? String(Number(raw) / 60_000) : '';
			else out[f.key] = raw === undefined || raw === null ? '' : String(raw);
		}
		return out;
	});
	// Only what was changed here is kept, so a save from somewhere else still
	// shows up in the other fields.
	let edits = $state<Values>({});
	const now = $derived<Values>({ ...stored, ...edits });
	const dirty = $derived(form.fields.some((f) => now[f.key] !== stored[f.key]));
	const single = $derived(form.fields.length === 1 && form.fields[0].type === 'toggle');
	let busy = $state(false);

	function read(f: FieldSpec): unknown {
		const v = now[f.key];
		if (typeof v === 'boolean') return v;
		if (f.type === 'number') {
			if (!v.trim()) {
				if (f.empty !== undefined) return f.empty;
				if (f.when && !f.when(now)) return undefined;
				throw new Error(`${f.label} can’t be empty.`);
			}
			const n = Number(v);
			if (!Number.isFinite(n) || n < 0) throw new Error(`${f.label} must be a number, 0 or more.`);
			return f.decimals ? Math.round(n * 100) / 100 : Math.round(f.minutes ? n * 60_000 : n);
		}
		if (f.type === 'secret') return v.trim() || undefined;
		if (f.type === 'models') return v.split('\n').filter(Boolean);
		if (f.type === 'lines') {
			const lines = v.split('\n').map((x) => x.trim()).filter(Boolean);
			if (f.key !== 'repos') return lines;
			return lines.map((line) => {
				const [owner, repo, more] = line.split('/');
				if (!owner || !repo || more !== undefined) throw new Error(`“${line}” should be written as owner/name.`);
				return { owner, repo };
			});
		}
		return v.trim();
	}
	async function save(extra: Conf = {}) {
		if (busy) return;
		busy = true;
		const ok = await act(async () => {
			const body: Conf = { ...form.extra, ...(project ? { project } : {}) };
			for (const f of form.fields) {
				const v = read(f);
				if (v !== undefined) body[f.key] = v;
			}
			await post('/config/' + form.action, { ...(form.body?.(body) ?? body), ...extra });
			await saved();
		}, 'Saved.');
		// A switch that did not go through returns to what is stored.
		if (ok || untrack(() => single)) edits = {};
		busy = false;
	}
	// A stored value that is no longer offered stays in the list. Without it the
	// field would look empty, and the next save would change it.
	function choices(f: FieldSpec, v = stored[f.key] as string, unset = f.unset ?? 'Default') {
		const list: ({ value: string; label: string } | (typeof models)[number])[] | undefined = f.type?.startsWith('model') ? [{ value: '', label: unset }, ...(f.auto ? [{ value: 'auto', label: 'Auto' }] : []), ...models] : (f.choices?.(conf) ?? f.options);
		if (!list || !v || list.some((o) => ('group' in o ? o.options.some((x) => x.value === v) : o.value === v))) return list;
		return [...list, { value: v, label: `${v} (${!f.type?.startsWith('model') ? 'unknown' : ((conf.disabledModels as string[] | null) ?? []).includes(v) ? 'turned off, so not used' : 'not in the list'})` }];
	}
	// An ordered list of models is one menu per model and an empty one to add more.
	function setLine(f: FieldSpec, i: number, v: string) {
		const lines = (now[f.key] as string).split('\n').filter(Boolean);
		lines[i] = v;
		edits[f.key] = [...new Set(lines.filter(Boolean))].join('\n');
	}
	async function clear(f: FieldSpec) {
		if (await dialogs.confirm({ title: `Remove the stored ${f.label.toLowerCase()}?`, ok: 'Remove', danger: true })) await save({ [f.clear!]: true });
	}
</script>

<form
	onsubmit={(ev) => {
		ev.preventDefault();
		void save();
	}}
>
	<Section title={form.title} foot={form.foot} padded>
		{#each form.fields as f (f.key)}
			{#if !f.when || f.when(now)}
				{#if f.type === 'toggle'}
					<Toggle label={f.label} help={f.hint?.(conf) ?? f.help} bind:checked={() => now[f.key] as boolean, (v) => (edits[f.key] = v)} onchange={() => single && void save()} />
				{:else if f.type === 'models'}
					{const lines = $derived([...(now[f.key] as string).split('\n').filter(Boolean), ''])}
					{#each lines as line, i (i)}
						<Field
							label={i ? `${f.label}, choice ${i + 1}` : f.label}
							bind:value={() => line, (v) => setLine(f, i, v)}
							options={choices(f, line, line ? 'Remove' : i ? 'Add another model…' : 'None')}
							help={i === lines.length - 1 ? f.help : undefined}
						/>
					{/each}
				{:else}
					<Field
						label={f.label}
						bind:value={() => now[f.key] as string, (v) => (edits[f.key] = v)}
						type={f.type === 'secret' ? 'password' : f.type === 'number' ? 'number' : 'text'}
						rows={f.type === 'area' || f.type === 'lines' ? 5 : 0}
						options={choices(f)}
						placeholder={f.type === 'secret' && f.isSet?.(conf) ? 'Stored. Type to replace it.' : f.placeholder}
						help={f.hint?.(conf) ?? f.help}
						mono={f.mono}
					/>
					{#if f.clear && f.isSet?.(conf)}<div><Btn danger onclick={() => clear(f)}>Remove stored {f.label}…</Btn></div>{/if}
				{/if}
			{/if}
		{/each}
		{#if !single && dirty}
			<div class="hrow end">
				<Btn onclick={() => (edits = {})}>Undo changes</Btn>
				<Btn primary type="submit" {busy}>Save</Btn>
			</div>
		{/if}
	</Section>
</form>

<style>
	.end {
		justify-content: flex-end;
	}
</style>
