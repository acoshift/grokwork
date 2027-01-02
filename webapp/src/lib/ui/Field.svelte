<script lang="ts">
	import Complete from './Complete.svelte';
	type Option = string | { value: string; label: string } | { group: string; options: { value: string; label: string }[] };
	interface Props {
		label: string;
		value?: string;
		type?: 'text' | 'password' | 'number' | 'date';
		/** More than 0 makes a text area. With type password its text is hidden, and unlike
		 * in a password field, line breaks stay. */
		rows?: number;
		options?: Option[];
		placeholder?: string;
		help?: string;
		mono?: boolean;
		autofocus?: boolean;
		/** For a text area: what this project has can be picked with #, skills with /, and files with @. */
		project?: string;
		/** The session it is for, whose own files can be picked too. */
		session?: string;
		/** People read the text and not an agent, so no skills and no files. */
		people?: boolean;
		onchange?: () => void;
	}
	let { label, value = $bindable(''), type = 'text', rows = 0, options, placeholder, help, mono, autofocus, project, session, people, onchange }: Props = $props();
	const id = $props.id();
	let box = $state<HTMLTextAreaElement>();

	function focus(node: HTMLElement) {
		if (autofocus) node.focus();
	}
</script>

{#snippet opt(o: Exclude<Option, { group: string }>)}
	{#if typeof o === 'string'}<option value={o}>{o}</option>{:else}<option value={o.value}>{o.label}</option>{/if}
{/snippet}

<div class="field">
	<label for={id}>{label}</label>
	{#if options}
		<select {id} bind:value {onchange} aria-describedby={help ? id + 'h' : undefined}>
			{#each options as o}
				{#if typeof o === 'object' && 'group' in o}
					<optgroup label={o.group}>{#each o.options as inner}{@render opt(inner)}{/each}</optgroup>
				{:else}{@render opt(o)}{/if}
			{/each}
		</select>
	{:else if rows}
		<textarea bind:this={box} {id} bind:value {rows} {placeholder} class={{ mono, hide: type === 'password' }} {onchange} aria-describedby={help ? id + 'h' : undefined} {@attach focus} {...type === 'password' ? { autocomplete: 'off', autocapitalize: 'off', autocorrect: 'off', spellcheck: false } : {}}></textarea>
		{#if project}<Complete {box} {project} {session} {people} />{/if}
	{:else}
		<!-- A number stays a string here: an empty field and 0 mean different things. -->
		<input
			{id}
			type={type === 'number' ? 'text' : type}
			inputmode={type === 'number' ? 'decimal' : undefined}
			autocomplete={type === 'password' ? 'new-password' : 'off'}
			bind:value
			{placeholder}
			class={{ mono }}
			{onchange}
			aria-describedby={help ? id + 'h' : undefined}
			{@attach focus}
		/>
	{/if}
	{#if help}<p id={id + 'h'}>{help}</p>{/if}
</div>

<style>
	.field {
		display: flex;
		flex-direction: column;
		gap: 6px;
		min-width: 0;
	}
	label {
		font-size: 15px;
		line-height: 20px;
		font-weight: 600;
	}
	p {
		font-size: 13px;
		line-height: 18px;
		color: var(--sec);
	}
	input,
	select,
	textarea {
		width: 100%;
		min-height: 48px;
		padding: 9px 17px;
		border: 0;
		border-radius: 24px;
		background: var(--fill);
		/* Under 16px, iOS zooms the page when the field takes focus. */
		font-size: 17px;
	}
	textarea {
		padding-block: 12px;
		border-radius: 20px;
		resize: vertical;
		line-height: 1.4;
	}
	.hide {
		-webkit-text-security: disc;
	}
	input.mono,
	textarea.mono {
		font-size: 16px;
	}
	select {
		appearance: none;
		padding-right: 42px;
		background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='%238a8a90' stroke-width='2.4' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='m8 9.500 4-4 4 4M8 14.500l4 4 4-4'/%3E%3C/svg%3E");
		background-repeat: no-repeat;
		background-position: right 15px center;
		background-size: 15px;
		text-overflow: ellipsis;
	}
	:global([data-ui='mac']) label {
		font-size: 14px;
	}
	:global([data-ui='mac']) p {
		font-size: 12px;
		line-height: 17px;
	}
	:global([data-ui='mac']) :is(input, select, textarea) {
		min-height: 36px;
		padding: 6px 14px;
		border-radius: 18px;
		font-size: 14px;
	}
	:global([data-ui='mac']) textarea {
		padding-block: 9px;
		border-radius: 16px;
	}
	:global([data-ui='mac']) select {
		padding-right: 34px;
		background-position: right 11px center;
		background-size: 13px;
	}
	:global([data-ui='mac']) .mono {
		font-size: 13px;
	}
</style>
