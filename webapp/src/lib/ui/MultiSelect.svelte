<script lang="ts">
	import { tick, type Snippet } from 'svelte';
	import { device } from '#lib/device.svelte.ts';
	import Icon from './Icon.svelte';

	// A field for several choices: what is chosen as chips, and a list that stays open
	// while somebody picks.
	interface Option {
		value: string;
		label: string;
		help?: string;
	}
	interface Props {
		label: string;
		options: Option[];
		value: string[];
		placeholder: string;
		/** Said in the field while there is nothing to choose from: loading, an error, or none. */
		note?: string;
		/** In front of each choice, in the size that fits there: somebody's picture. */
		lead?: Snippet<[Option, number]>;
	}
	let { label, options, value = $bindable(), placeholder, note, lead }: Props = $props();

	const id = $props.id();
	let box: HTMLDivElement;
	let trigger: HTMLButtonElement;
	let pop: HTMLDivElement;
	let field = $state<HTMLInputElement>();
	let list = $state<HTMLDivElement>();
	let open = $state(false);
	let up = $state(false);
	let q = $state('');
	let at = $state(-1);

	const plain = (s: string) => s.normalize('NFC').toLowerCase();
	const long = $derived(options.length >= 8);
	const rows = $derived(long ? options.filter((o) => plain(o.label).includes(plain(q.trim()))) : options);
	const chosen = $derived(value.map((v) => options.find((o) => o.value === v)).filter((o) => !!o));
	const active = $derived(rows[at] && `${id}-${at}`);
	// A finger needs no marked row, and no keyboard over the list before it asks for one.
	const fine = () => matchMedia('(pointer: fine)').matches;

	function toggle(v: string) {
		value = value.includes(v) ? value.filter((x) => x !== v) : [...value, v];
	}
	function remove(v: string) {
		toggle(v);
		trigger.focus(); // the button that had the focus is gone
	}

	function opening(ev: ToggleEvent) {
		open = ev.newState === 'open';
		if (!open) return;
		q = '';
		at = fine() ? 0 : -1;
		trigger.focus(); // where the focus goes back to; Safari does not give it to a pressed button
		place();
	}
	function opened(ev: ToggleEvent) {
		if (ev.newState === 'open') (field && fine() ? field : list)?.focus({ preventScroll: true });
	}

	function onTrigger(ev: KeyboardEvent) {
		if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
			ev.preventDefault();
			pop.showPopover();
		} else if (ev.key === 'Backspace' && !ev.repeat && chosen.length) toggle(chosen.at(-1)!.value);
	}

	function onList(ev: KeyboardEvent) {
		if (ev.isComposing) return;
		const typing = ev.target === field;
		const last = rows.length - 1;
		if (ev.key === 'Escape') pop.hidePopover();
		else if (ev.key === 'Tab') return pop.hidePopover(); // and on from the field
		else if (ev.key === 'ArrowDown') at = at >= last ? 0 : at + 1;
		else if (ev.key === 'ArrowUp') at = at <= 0 ? last : at - 1;
		else if (ev.key === 'Home' && !typing) at = 0;
		else if (ev.key === 'End' && !typing) at = last;
		else if (ev.key === 'Enter' || (ev.key === ' ' && !typing)) {
			if (rows[at] && !ev.repeat) toggle(rows[at].value);
		} else if (ev.key === 'Backspace' && !q) {
			// Not while the key that emptied the search is still down.
			if (!ev.repeat && chosen.length) toggle(chosen.at(-1)!.value);
		} else return;
		// Or the sheet closes, or its form is sent.
		ev.preventDefault();
		ev.stopPropagation();
		void tick().then(() => list?.querySelector('.at')?.scrollIntoView({ block: 'nearest' }));
	}

	// Under the field, or over it where there is more room, such as above a phone's keyboard.
	function place() {
		const a = box.getBoundingClientRect();
		const v = visualViewport;
		const top = v?.offsetTop ?? 0;
		const over = a.top - top - 14;
		const under = top + (v?.height ?? innerHeight) - a.bottom - 14;
		up = under < 260 && over > under;
		pop.style.left = `${a.left}px`;
		pop.style.width = `${a.width}px`;
		pop.style.maxHeight = `${Math.max(96, Math.min(340, up ? over : under))}px`;
		pop.style.top = `${up ? a.top - 6 : a.bottom + 6}px`;
		pop.style.translate = up ? '0 -100%' : 'none';
	}
	$effect(() => {
		if (!open) return;
		// The field grows with its chips, and a sheet moves when it does.
		const size = new ResizeObserver(place);
		size.observe(box);
		addEventListener('scroll', place, { capture: true, passive: true });
		addEventListener('resize', place);
		visualViewport?.addEventListener('resize', place);
		visualViewport?.addEventListener('scroll', place);
		return () => {
			size.disconnect();
			removeEventListener('scroll', place, { capture: true });
			removeEventListener('resize', place);
			visualViewport?.removeEventListener('resize', place);
			visualViewport?.removeEventListener('scroll', place);
		};
	});
</script>

<div class="field">
	<span class="label" aria-hidden="true">{label}</span>
	<div class="box" bind:this={box}>
		<!-- It lies under the chips, because a button cannot hold their buttons. -->
		<button
			bind:this={trigger}
			type="button"
			class="trigger"
			popovertarget={id}
			disabled={!options.length}
			aria-haspopup="listbox"
			aria-expanded={open}
			aria-label="{label}: {chosen.map((o) => o.label).join(', ') || (options.length ? placeholder : (note ?? placeholder))}"
			onkeydown={onTrigger}
		></button>
		{#if chosen.length}
			<ul class="chips" aria-label="Chosen">
				{#each chosen as o (o.value)}
					<li class={{ led: lead }}>
						{@render lead?.(o, device.mac ? 20 : 24)}
						<span class="trunc" title={o.label}>{o.label}</span>
						<button type="button" aria-label="Remove {o.label}" onclick={() => remove(o.value)}><Icon name="close" size={12} weight={2.4} /></button>
					</li>
				{/each}
			</ul>
		{:else}
			<span class="none" role={options.length ? undefined : 'status'}>{options.length ? placeholder : note}</span>
		{/if}
		{#if options.length}<span class="chev"><Icon name="updown" size={14} weight={2.4} /></span>{/if}
	</div>
</div>

<!-- The popover is above the sheet's scrolling, and gives click outside. -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
	bind:this={pop}
	{id}
	popover="auto"
	class={['pop', { up }]}
	onbeforetoggle={opening}
	ontoggle={opened}
	onkeydown={onList}
	onmousedown={(ev) => {
		if (ev.target !== field) ev.preventDefault(); // the search keeps the focus
	}}
>
	{#if open}
		{#if long}
			<div class="search">
				<Icon name="search" size={15} />
				<input
					bind:this={field}
					bind:value={q}
					oninput={() => (at = 0)}
					type="text"
					placeholder="Search"
					autocomplete="off"
					autocapitalize="off"
					autocorrect="off"
					spellcheck="false"
					enterkeyhint="done"
					role="combobox"
					aria-label="Search"
					aria-autocomplete="list"
					aria-expanded="true"
					aria-controls="{id}-list"
					aria-activedescendant={active}
				/>
			</div>
		{/if}
		<div bind:this={list} id="{id}-list" class="list" role="listbox" aria-label={label} aria-multiselectable="true" aria-activedescendant={active} tabindex="-1">
			{#each rows as o, i (o.value)}
				<!-- svelte-ignore a11y_click_events_have_key_events -->
				<div
					class={['row', { at: i === at }]}
					id="{id}-{i}"
					role="option"
					tabindex="-1"
					aria-selected={value.includes(o.value)}
					onclick={() => {
						toggle(o.value);
						at = fine() ? i : -1;
					}}
				>
					<span class="mark">{#if value.includes(o.value)}<Icon name="check" size={16} weight={2.4} />{/if}</span>
					{@render lead?.(o, device.mac ? 24 : 30)}
					<span class="text">
						<span class="trunc" title={o.label}>{o.label}</span>
						{#if o.help}<span class="help">{o.help}</span>{/if}
					</span>
				</div>
			{/each}
		</div>
		{#if !rows.length}<p role="status">Nothing found.</p>{/if}
	{/if}
</div>

<style>
	.field {
		display: flex;
		flex-direction: column;
		gap: 6px;
		min-width: 0;
	}
	.label {
		font-size: 15px;
		line-height: 20px;
		font-weight: 600;
	}
	.box {
		position: relative;
		display: flex;
		align-items: center;
		min-height: 48px;
		padding: 8px 42px 8px 8px;
		border-radius: 24px;
		background: var(--fill);
		font-size: 17px;
	}
	.trigger {
		position: absolute;
		inset: 0;
		padding: 0;
		border: 0;
		border-radius: inherit;
		background: none;
	}
	.none,
	.chev,
	.chips {
		position: relative;
		pointer-events: none;
	}
	.none {
		padding: 0 9px;
		color: var(--sec);
	}
	.chev {
		position: absolute;
		top: 0;
		right: 15px;
		display: flex;
		align-items: center;
		height: 48px;
		color: #8a8a90; /* as in Field's select */
	}
	.chips {
		display: flex;
		flex-wrap: wrap;
		gap: 8px 6px;
		min-width: 0;
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		align-items: center;
		min-width: 0;
		max-width: 100%;
		height: 32px;
		padding-left: 11px;
		border-radius: 16px;
		background: var(--ctl);
		font-size: 15px;
	}
	li.led {
		gap: 8px;
		padding-left: 4px;
	}
	/* The name's own space does for the gap to this one. */
	li.led button {
		margin-left: -8px;
	}
	/* Thai has marks above and below the line, which a tight one cuts off. */
	.trunc {
		line-height: 1.6;
	}
	li button {
		position: relative;
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
		width: 32px;
		height: 32px;
		padding: 0;
		border: 0;
		border-radius: 9px;
		background: none;
		color: var(--sec);
		pointer-events: auto;
	}
	/* Bigger for a finger than it looks. */
	li button::after {
		content: '';
		position: absolute;
		inset: -6px -3px -6px -9px;
	}
	.pop {
		position: fixed;
		inset: auto;
		margin: 0;
		padding: 5px;
		border: 0;
		border-radius: 24px;
		background: var(--menu);
		color: var(--ink);
		-webkit-backdrop-filter: blur(24px);
		backdrop-filter: blur(24px);
		box-shadow: var(--lift), 0 10px 34px rgba(0, 0, 0, 0.18);
		font-size: 16px;
	}
	.pop:popover-open {
		display: flex;
		flex-direction: column;
	}
	/* The search stays next to the field, and does not move while the list gets shorter. */
	.pop.up {
		flex-direction: column-reverse;
	}
	.search {
		display: flex;
		align-items: center;
		flex: none;
		gap: 8px;
		margin-bottom: 5px;
		padding: 0 11px;
		border-radius: 19px;
		background: var(--fill);
		color: var(--sec);
	}
	.up .search {
		margin: 5px 0 0;
	}
	.search:focus-within {
		outline: 2px solid color-mix(in srgb, var(--run) 65%, transparent);
	}
	input {
		flex: 1;
		min-width: 0;
		height: 44px;
		padding: 0;
		border: 0;
		outline: 0;
		background: none;
		color: var(--ink);
		/* Under 16px, iOS zooms the page when the field takes focus. */
		font-size: 16px;
	}
	.list {
		min-height: 0;
		overflow-y: auto;
		overscroll-behavior: contain;
		outline: 0;
	}
	.row {
		display: flex;
		align-items: center;
		gap: 9px;
		min-height: 44px;
		padding: 5px 12px 5px 9px;
		border-radius: 19px;
		cursor: pointer;
		-webkit-tap-highlight-color: transparent;
	}
	.row.at {
		background: var(--fill);
	}
	.mark {
		display: flex;
		justify-content: center;
		flex: none;
		width: 18px;
		color: var(--ink);
	}
	.text {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}
	.help {
		font-size: 12px;
		line-height: 16px;
		color: var(--sec);
	}
	p {
		padding: 11px 12px;
		color: var(--sec);
	}
	@media (hover: hover) {
		.row:hover {
			background: var(--fill);
		}
		li button:hover {
			color: var(--ink);
		}
	}
	:global([data-ui='mac']) .label {
		font-size: 14px;
	}
	:global([data-ui='mac']) .box {
		min-height: 36px;
		padding: 5px 34px 5px 5px;
		border-radius: 18px;
		font-size: 14px;
	}
	:global([data-ui='mac']) .none {
		padding: 0 5px;
	}
	:global([data-ui='mac']) .chev {
		right: 11px;
		height: 36px;
	}
	:global([data-ui='mac']) .chips {
		gap: 3px;
	}
	:global([data-ui='mac']) li {
		height: 26px;
		padding-left: 10px;
		border-radius: 13px;
		font-size: 13px;
	}
	:global([data-ui='mac']) li.led {
		gap: 6px;
		padding-left: 3px;
	}
	:global([data-ui='mac']) li.led button {
		margin-left: -6px;
	}
	:global([data-ui='mac']) li button {
		width: 26px;
		height: 26px;
		border-radius: 13px;
	}
	:global([data-ui='mac']) li button::after {
		content: none;
	}
	:global([data-ui='mac']) .pop {
		border-radius: 20px;
		font-size: 14px;
	}
	:global([data-ui='mac']) .search {
		padding: 0 12px;
		border-radius: 15px;
	}
	:global([data-ui='mac']) input {
		height: 32px;
		font-size: 14px;
	}
	:global([data-ui='mac']) .row {
		gap: 6px;
		min-height: 32px;
		padding: 3px 10px 3px 8px;
		border-radius: 14px;
	}
	:global([data-ui='mac']) .help {
		font-size: 11px;
		line-height: 14px;
		padding-bottom: 2px;
	}
	:global([data-ui='mac']) p {
		padding: 6px 8px;
	}
</style>
