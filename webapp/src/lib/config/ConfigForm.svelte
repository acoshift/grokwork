<script lang="ts">
	import { Btn, Field, Section, Segmented, Toggle } from '#lib/ui/index.ts';
	import { act, dialogs } from '#lib/ui/dialogs.svelte.ts';
	import type { Editor } from './editor.svelte';
	import ModelOrder from './ModelOrder.svelte';
	import { modelName, notUsed, strings, autoOf, type Groups } from './models';
	import type { FieldSpec, FormSpec } from './schema';

	// The fields of one form. The page has the button that saves it.
	let { form, editor, models = [] }: { form: FormSpec; editor: Editor; models?: Groups } = $props();

	const conf = $derived(editor.conf);
	const now = $derived(editor.now(form));
	const stored = $derived(editor.stored(form));
	const text = (f: FieldSpec) => now[f.key] as string;
	const help = (f: FieldSpec) => f.hint?.(conf) ?? f.help;

	const parts = $derived.by(() => {
		const out: { title?: string; fields: FieldSpec[] }[] = [];
		for (const f of form.fields) {
			if (f.when && !f.when(now)) continue;
			if (f.head || !out.length) out.push({ title: f.head ?? form.title, fields: [] });
			out.at(-1)!.fields.push(f);
		}
		return out;
	});

	// A stored value that is no longer offered stays in the list. Without it the
	// field would look empty, and the next save would change it.
	function choices(f: FieldSpec) {
		const model = f.type === 'model' || f.type === 'task';
		const v = stored[f.key] as string;
		const list = model ? [...(f.type === 'task' ? [{ value: '', label: 'Choose a model' }] : [{ value: '', label: f.unset ?? 'Default' }]), ...models] : (f.choices?.(conf) ?? f.options);
		if (!list || !v || v === 'auto' || list.some((o) => ('group' in o ? o.options.some((x) => x.value === v) : o.value === v))) return list;
		return [...list, { value: v, label: model ? `${modelName(v)} (${notUsed(conf, v) || 'not offered'})` : `${v} (unknown)` }];
	}
	function auto(on: string) {
		const was = stored.model as string;
		editor.set(form, 'model', on === 'auto' ? 'auto' : was !== 'auto' ? was : (strings(autoOf(conf).standard)[0] ?? ''));
	}
	async function clear(f: FieldSpec) {
		if (await dialogs.confirm({ title: `Remove the stored ${f.label.replace(/^(?!API)./, (x) => x.toLowerCase())}?`, ok: 'Remove', danger: true })) await act(() => editor.clear(form, f), 'Removed.');
	}
</script>

<form
	onsubmit={(ev) => {
		ev.preventDefault();
		if (editor.dirty) void act(editor.save, 'Saved.');
	}}
>
	{#each parts as part, n (part.title ?? n)}
		<Section title={part.title} foot={n === parts.length - 1 ? form.foot : undefined} padded>
			{#each part.fields as f (f.key)}
				{#if f.type === 'toggle'}
					<Toggle label={f.label} help={help(f)} bind:checked={() => now[f.key] as boolean, (v) => editor.set(form, f.key, v)} />
				{:else if f.type === 'segment'}
					<div class="group">
						{#if f.label !== part.title}<strong>{f.label}</strong>{/if}
						<Segmented label={f.label} options={f.options ?? []} value={text(f)} onpick={(v) => editor.set(form, f.key, v)} />
						{#if help(f)}<p>{help(f)}</p>{/if}
					</div>
				{:else if f.type === 'task'}
					<Segmented label="How the model is chosen" options={[{ value: 'auto', label: 'Auto' }, { value: 'one', label: 'One model' }]} value={text(f) === 'auto' ? 'auto' : 'one'} onpick={auto} />
					{#if text(f) === 'auto'}<p>A small model judges each new task, and the first model for that kind of task whose plan has room is used.</p>
					{:else}<Field label={f.label} bind:value={() => text(f), (v) => editor.set(form, f.key, v)} options={choices(f)} help="Required. Without one, no session can start." />{/if}
				{:else if f.type === 'models'}
					<div class="group">
						<ModelOrder label={f.label} value={text(f).split('\n').filter(Boolean)} {conf} {models} unset={f.unset} auto={form.id === 'tasks'} onchange={(v) => editor.set(form, f.key, v.join('\n'))} />
						{#if help(f)}<p>{help(f)}</p>{/if}
					</div>
				{:else if f.type === 'percent'}
					<label class="group">
						<span class="line"><strong>{f.label}</strong><span>{text(f)}% full</span></span>
						<input type="range" min="1" max="100" value={text(f)} style:--at="{text(f)}%" oninput={(ev) => editor.set(form, f.key, ev.currentTarget.value)} />
						{#if help(f)}<p>{help(f)}</p>{/if}
					</label>
				{:else}
					<Field
						label={f.label}
						bind:value={() => text(f), (v) => editor.set(form, f.key, v)}
						type={f.type === 'secret' ? 'password' : f.type === 'number' ? 'number' : 'text'}
						rows={f.type === 'area' || f.type === 'lines' ? 4 : 0}
						options={choices(f)}
						placeholder={f.type === 'secret' && f.isSet?.(conf) ? 'Stored. Type to replace it.' : f.placeholder}
						help={help(f)}
						mono={f.mono}
					/>
					{#if f.clear && f.isSet?.(conf)}<div><Btn danger onclick={() => clear(f)}>Remove the stored one…</Btn></div>{/if}
				{/if}
			{/each}
		</Section>
	{/each}
	<!-- Return in a field saves, as long as the form has a button for it. -->
	<button type="submit" hidden>Save</button>
</form>

<style>
	form {
		display: flex;
		flex-direction: column;
		gap: 26px;
		min-width: 0;
	}
	.group {
		display: flex;
		flex-direction: column;
		gap: 8px;
		min-width: 0;
	}
	strong {
		font-size: 15px;
		line-height: 20px;
		font-weight: 600;
	}
	p {
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	.line {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 12px;
	}
	input {
		appearance: none;
		width: 100%;
		height: 30px;
		margin: 0;
		background: none;
		cursor: pointer;
	}
	input::-webkit-slider-runnable-track {
		height: 6px;
		border-radius: 3px;
		background: linear-gradient(to right, var(--ink) var(--at), var(--off) var(--at));
	}
	input::-moz-range-track {
		height: 6px;
		border-radius: 3px;
		background: linear-gradient(to right, var(--ink) var(--at), var(--off) var(--at));
	}
	input::-webkit-slider-thumb {
		appearance: none;
		width: 24px;
		height: 24px;
		margin-top: -9px;
		border-radius: 50%;
		background: var(--ink);
		box-shadow: 0 0 0 3px var(--bg);
	}
	input::-moz-range-thumb {
		width: 24px;
		height: 24px;
		border: 0;
		border-radius: 50%;
		background: var(--ink);
	}
	:global([data-ui='mac']) strong {
		font-size: 14px;
	}
	:global([data-ui='mac']) p {
		font-size: 12px;
		line-height: 17px;
	}
</style>
