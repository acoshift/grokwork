<script lang="ts">
	import { tick, type Snippet } from 'svelte';
	import { device } from '#lib/device.svelte.ts';
	import { bytes } from '#lib/format.ts';
	import { act } from './dialogs.svelte';
	import { attachFiles, encodeAll, type Attachment } from './files';
	import Complete from './Complete.svelte';
	import { readDraft, writeDraft } from './drafts';
	import Icon from './Icon.svelte';
	import Spinner from './Spinner.svelte';

	interface Props {
		label: string;
		/** Keeps an unsent message under this name until it is sent. */
		draft: string;
		attach?: boolean;
		/** Its pull requests, issues, cases, and sessions can be picked while typing. */
		project?: string;
		/** The session it is for, whose own files can be picked too. */
		session?: string;
		/** People read the message and not an agent, so no skills (/) and no files (@). */
		people?: boolean;
		/** Messages that the agent suggests. One that is picked can still be changed. */
		next?: string[];
		/** What this person sent here before, the newest last. The up arrow brings it back. */
		sent?: string[];
		send: (text: string, attachments: Attachment[]) => Promise<unknown>;
		/** A line under the text while there is something to send. */
		below?: Snippet;
		/** A round button beside the box, such as Stop. */
		beside?: Snippet;
		/** After a message went out, in place of waiting for the next one. */
		onsent?: () => void;
		/** In a sheet, which is the box already: no frame, and the buttons under the text. */
		sheet?: boolean;
	}
	let { label, draft, attach, project, session, people, next, sent = [], send, below, beside, onsent, sheet }: Props = $props();

	// svelte-ignore state_referenced_locally
	let text = $state(readDraft(draft));
	let files = $state.raw<File[]>([]);
	let sending = $state(false);
	let over = $state(false);
	let box = $state<HTMLTextAreaElement>()!;
	let complete = $state<Complete>();
	const ready = $derived((text.trim() !== '' || files.length > 0) && !sending);

	$effect(() => {
		writeDraft(draft, text);
		fit();
	});
	// Grows with the text, up to the CSS maximum.
	function fit() {
		box.style.height = 'auto';
		box.style.height = `${box.scrollHeight}px`;
	}

	// What was sent from this box may not be in sent yet, because its run has not ended.
	let here = $state.raw<string[]>([]);
	const past = $derived([...sent, ...here.filter((t) => !sent.includes(t))].filter((t, i, all) => t !== all[i + 1]));
	// How far back the up arrow has gone. What it brought counts as long as nobody changes it.
	let back = 0;
	const recalled = () => back > 0 && text === past.at(-back);

	/** Goes through earlier messages, as a shell does. Inside a text the arrows still move
	 * the caret: only the first line goes further back, and only the last one forward. */
	function recall(ev: KeyboardEvent): boolean {
		if (ev.metaKey || ev.ctrlKey || ev.altKey || ev.shiftKey || ev.isComposing || (text && !recalled())) return false;
		if (!text) back = 0;
		const at = box.selectionStart;
		if (at !== box.selectionEnd) return false;
		let to = back;
		if (ev.key === 'ArrowUp' && !text.slice(0, at).includes('\n')) to = Math.min(back + 1, past.length);
		else if (ev.key === 'ArrowDown' && back && !text.slice(at).includes('\n')) to = back - 1;
		else if (ev.key === 'Escape' && back) to = 0;
		if (to === back) return false;
		back = to;
		void take(to ? past.at(-to)! : '');
		return true;
	}

	async function submit() {
		if (!ready) return;
		sending = true;
		const name = draft;
		const ok = await act(async () => send(text.trim(), await encodeAll(files)));
		sending = false;
		if (!ok) return;
		// Nothing else does it for a box that is gone by now, such as in a closed sheet.
		writeDraft(name, '');
		if (text.trim()) here = [...here, text.trim()];
		back = 0;
		text = '';
		files = [];
		if (onsent) onsent();
		else box?.focus();
	}
	function key(ev: KeyboardEvent) {
		if (recall(ev)) return ev.preventDefault();
		// A bare Return stays a new line: messages here run to several paragraphs.
		if (ev.key === 'Enter' && (ev.metaKey || ev.ctrlKey) && !ev.isComposing) {
			ev.preventDefault();
			void submit();
		}
	}
	export function focus() {
		// In a sheet that has just opened, it could not be measured before.
		fit();
		box.focus();
	}
	/** Puts an earlier message in the box. One that is being written stays before it. */
	export function again(s: string) {
		void take(text.trim() ? `${text.trimEnd()}\n\n${s}` : s);
	}
	async function take(s: string) {
		text = s;
		box.focus();
		await tick();
		box.setSelectionRange(s.length, s.length);
	}
	const add = (list: File[]) => (files = attachFiles(files, list));
	function paste(ev: ClipboardEvent) {
		const got = [...(ev.clipboardData?.files ?? [])];
		if (!attach || !got.length) return;
		ev.preventDefault();
		add(got);
	}
	function drop(ev: DragEvent) {
		if (!attach) return;
		ev.preventDefault();
		over = false;
		add([...(ev.dataTransfer?.files ?? [])]);
	}
</script>

{#snippet attachButton()}
	{#if attach}
		<label class="attach" title="Attach files">
			<Icon name="plus" size={device.mac ? 18 : 22} />
			<span class="sr">Attach files</span>
			<input
				type="file"
				multiple
				class="sr"
				onchange={(ev) => {
					add([...(ev.currentTarget.files ?? [])]);
					ev.currentTarget.value = '';
				}}
			/>
		</label>
	{/if}
{/snippet}

{#snippet mention()}
	{#if project}
		{#snippet sign(what: '#' | '/' | '@', name: string, title: string)}
			<!-- It must not take the focus, or the phone's keyboard goes. -->
			<button type="button" class="attach hash" {title} aria-label={name} onpointerdown={(ev) => ev.preventDefault()} onmousedown={(ev) => ev.preventDefault()} onclick={() => complete?.start(what)}>{what}</button>
		{/snippet}
		<!-- On a phone only in an empty box, where a skill goes, to leave room for the text. -->
		{#if !people && (device.mac || sheet || (!text && !(beside && device.phone)))}{@render sign('/', 'Skill', 'Use a skill (/)')}{/if}
		{#if !people}{@render sign('@', 'File', 'Name a file (@)')}{/if}
		{@render sign('#', 'Mention', 'Mention a pull request, issue, case, or session (# or ⌃Space)')}
	{/if}
{/snippet}

{#if next?.length && !text && !files.length && !sending}
	<div class="next" role="group" aria-label="Suggested messages">
		{#each next as s (s)}<button type="button" onclick={() => take(s)}>{s}</button>{/each}
	</div>
{/if}
<div class={['dock', { sheet }]}>
<form
	data-box
	class={[{ glass: !sheet, over, tall: files.length > 0 }]}
	onsubmit={(ev) => {
		ev.preventDefault();
		void submit();
	}}
	ondragover={(ev) => {
		if (attach) {
			ev.preventDefault();
			over = true;
		}
	}}
	ondragleave={() => (over = false)}
	ondrop={drop}
>
	{#if files.length}
		<ul>
			{#each files as f, i (f.name + i)}
				<li>
					<span class="trunc">{f.name}</span><span class="size">{bytes(f.size)}</span>
					<button type="button" aria-label="Remove {f.name}" onclick={() => (files = files.toSpliced(i, 1))}><Icon name="close" size={13} weight={2.4} /></button>
				</li>
			{/each}
		</ul>
	{/if}
	<div class="line">
		{@render attachButton()}
		<textarea bind:this={box} bind:value={text} rows="1" aria-label={label} placeholder={label} onkeydown={key} onpaste={paste}></textarea>
		{@render mention()}
		<button type="submit" class="send" disabled={!ready} aria-label="Send" title={device.mac ? 'Send (⌘ Return)' : undefined}>{#if sending}<Spinner size={16} label="Sending" />{:else}<Icon name="up" size={19} weight={2.4} />{/if}</button>
	</div>
	{#if below && (text.trim() || files.length)}{@render below()}{/if}
	{#if project}<Complete bind:this={complete} {box} {project} {session} {people} />{/if}
</form>
{@render beside?.()}
</div>

<style>
	.dock {
		display: flex;
		align-items: flex-end;
		gap: 10px;
		padding: 0 16px calc(12px + var(--safe-b));
	}
	:global([data-ui='phone']) .dock {
		padding-bottom: var(--dock);
	}
	.dock > :global(.btn) {
		width: 50px;
		min-height: 50px;
		border-radius: 25px;
		background: var(--glass);
		-webkit-backdrop-filter: var(--blur);
		backdrop-filter: var(--blur);
		box-shadow: var(--lift);
	}
	:global([data-ui='mac']) .dock > :global(.btn) {
		width: 44px;
		min-height: 44px;
	}
	form {
		flex: 1;
		min-width: 0;
		padding: 5px;
		border-radius: 25px;
	}
	.over {
		outline: 3px solid var(--run);
	}
	.size {
		flex: none;
		color: var(--sec);
	}
	.line {
		display: flex;
		align-items: flex-end;
		gap: 2px;
	}
	textarea {
		flex: 1;
		min-width: 0;
		max-height: 34dvh;
		padding: 9px 8px;
		border: 0;
		outline: 0;
		resize: none;
		background: none;
		font-size: 17px;
		line-height: 22px;
	}
	textarea:first-child {
		padding-left: 14px;
	}
	textarea::placeholder {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.attach {
		position: relative;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		flex: none;
		width: 40px;
		height: 40px;
		border-radius: 20px;
		cursor: pointer;
	}
	.attach:focus-within {
		outline: 3px solid color-mix(in srgb, var(--run) 65%, transparent);
	}
	.hash {
		width: 34px;
		padding: 0;
		border: 0;
		background: none;
		color: var(--sec);
		font-size: 19px;
	}
	/* While nobody writes, the box is only a box. */
	:global([data-ui='phone']) form:not(:focus-within) .hash {
		display: none;
	}
	:global([data-ui='phone']) .dock.sheet {
		padding: 0;
	}
	.sheet form {
		padding: 0;
		border-radius: 0;
	}
	.sheet .line {
		flex-wrap: wrap;
		gap: 4px;
	}
	.sheet textarea {
		flex: 1 0 100%;
		padding: 6px 0 10px;
	}
	:global([data-ui='phone']) .sheet .hash {
		display: inline-flex;
		width: 44px;
		height: 44px;
	}
	.sheet .attach:nth-child(2) {
		margin-left: -12px;
	}
	.sheet .send {
		width: 44px;
		height: 44px;
		margin-left: auto;
	}
	.next {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		gap: 8px;
		padding: 0 20px 12px;
	}
	.next button {
		max-width: 100%;
		min-height: 44px;
		padding: 9px 17px;
		border: 1px solid var(--line);
		border-radius: 22px;
		background: var(--bg);
		font-size: 15px;
		line-height: 20px;
		font-weight: 500;
		text-align: left;
	}
	.send {
		display: flex;
		align-items: center;
		justify-content: center;
		flex: none;
		width: 40px;
		height: 40px;
		border: 0;
		border-radius: 50%;
		background: var(--tint);
		color: var(--inv);
	}
	.send:disabled {
		opacity: 0.35;
	}
	ul {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
		padding: 5px 8px 6px;
		list-style: none;
	}
	li {
		display: flex;
		align-items: center;
		gap: 6px;
		max-width: 100%;
		padding: 2px 2px 2px 12px;
		border-radius: 16px;
		background: var(--fill);
		font-size: 13px;
	}
	li button {
		display: flex;
		padding: 8px;
		border: 0;
		background: none;
	}
	:global([data-ui='pad']) :is(.dock, .next),
	:global([data-ui='mac']) :is(.dock, .next) {
		width: 100%;
		max-width: 760px;
		margin-inline: auto;
	}
	:global([data-ui='mac']) .dock {
		padding: 0 28px 18px;
	}
	:global([data-ui='mac']) .next {
		padding-inline: 28px;
	}
	:global([data-ui='mac']) .next button {
		min-height: 32px;
		padding: 5px 14px;
		border-radius: 16px;
		font-size: 14px;
	}
	:global([data-ui='mac']) textarea {
		padding-block: 7px;
		font-size: 14px;
		line-height: 20px;
	}
	:global([data-ui='mac']) :is(.attach, .send) {
		width: 34px;
		height: 34px;
	}
	:global([data-ui='mac']) .hash {
		width: 28px;
		font-size: 16px;
	}
	:global([data-ui='mac']) form {
		border-radius: 22px;
	}
	@media (hover: hover) {
		.attach:hover,
		.next button:hover {
			background: var(--fill);
		}
	}
</style>
