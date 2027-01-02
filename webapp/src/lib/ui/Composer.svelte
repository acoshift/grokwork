<script lang="ts">
	import { tick } from 'svelte';
	import { device } from '#lib/device.svelte.ts';
	import { bytes } from '#lib/format.ts';
	import { act } from './dialogs.svelte';
	import { encodeAll, pickFiles, type Attachment } from './files';
	import Btn from './Btn.svelte';
	import Complete from './Complete.svelte';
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
	}
	let { label, draft, attach, project, session, people, next, sent = [], send }: Props = $props();

	const slot = $derived('draft:' + draft);
	// svelte-ignore state_referenced_locally
	let text = $state(sessionStorage.getItem(slot) ?? '');
	let files = $state.raw<File[]>([]);
	let sending = $state(false);
	let over = $state(false);
	let box = $state<HTMLTextAreaElement>()!;
	let complete = $state<Complete>();
	const ready = $derived((text.trim() !== '' || files.length > 0) && !sending);

	$effect(() => {
		if (text) sessionStorage.setItem(slot, text);
		else sessionStorage.removeItem(slot);
		// Grows with the text, up to the CSS maximum.
		box.style.height = 'auto';
		box.style.height = `${box.scrollHeight}px`;
	});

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
		const ok = await act(async () => send(text.trim(), await encodeAll(files)));
		sending = false;
		if (!ok) return;
		here = [...here, text.trim()];
		back = 0;
		text = '';
		files = [];
		box.focus();
	}
	function key(ev: KeyboardEvent) {
		if (recall(ev)) return ev.preventDefault();
		// A bare Return stays a new line: messages here run to several paragraphs.
		if (ev.key === 'Enter' && (ev.metaKey || ev.ctrlKey) && !ev.isComposing) {
			ev.preventDefault();
			void submit();
		}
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
	const add = (list: File[]) => (files = pickFiles(files, list));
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
		<label class="attach">
			<Icon name={device.mac ? 'clip' : 'plus'} size={device.mac ? 15 : 22} />
			{#if device.mac}Attach{:else}<span class="sr">Attach files</span>{/if}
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
			<button type="button" class="attach hash" {title} aria-label={name} onpointerdown={(ev) => ev.preventDefault()} onmousedown={(ev) => ev.preventDefault()} onclick={() => complete?.start(what)}>{what}{#if device.mac}<span>{name}</span>{/if}</button>
		{/snippet}
		<!-- On a phone only in an empty box, where a skill goes, to leave room for the text. -->
		{#if !people && (device.mac || !text)}{@render sign('/', 'Skill', 'Use a skill (/)')}{/if}
		{#if !people}{@render sign('@', 'File', 'Name a file (@)')}{/if}
		{@render sign('#', 'Mention', 'Mention a pull request, issue, case, or session (# or ⌃Space)')}
	{/if}
{/snippet}

{#if next?.length && !text && !files.length && !sending}
	<div class="next" role="group" aria-label="Suggested messages">
		{#each next as s (s)}<button type="button" onclick={() => take(s)}>{s}</button>{/each}
	</div>
{/if}
<form
	data-box
	class={{ over }}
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
					<span class="trunc">{f.name}</span><span class="sec">{bytes(f.size)}</span>
					<button type="button" aria-label="Remove {f.name}" onclick={() => (files = files.toSpliced(i, 1))}><Icon name="close" size={13} weight={2.4} /></button>
				</li>
			{/each}
		</ul>
	{/if}
	<div class="line">
		{#if !device.mac}{@render attachButton()}{/if}
		<textarea bind:this={box} bind:value={text} rows="1" aria-label={label} placeholder={label} onkeydown={key} onpaste={paste}></textarea>
		{#if !device.mac}
			{@render mention()}
			<button type="submit" class="send" disabled={!ready} aria-label="Send">{#if sending}<Spinner size={16} label="Sending" />{:else}<Icon name="up" size={19} weight={2.4} />{/if}</button>
		{/if}
	</div>
	{#if device.mac}
		<div class="tools">
			{@render attachButton()}
			{@render mention()}
			<span class="grow"></span>
			<span class="small sec">⌘ Return</span>
			<Btn primary type="submit" disabled={!ready} busy={sending}>Send</Btn>
		</div>
	{/if}
	{#if project}<Complete bind:this={complete} {box} {project} {session} {people} />{/if}
</form>

<style>
	form {
		margin: 0 16px calc(12px + var(--safe-b));
		padding: 5px;
		border-radius: 26px;
		background: var(--glass);
		-webkit-backdrop-filter: blur(20px) saturate(1.6);
		backdrop-filter: blur(20px) saturate(1.6);
		box-shadow: var(--shadow);
	}
	:global([data-ui='phone']) form {
		margin-bottom: var(--dock);
	}
	.over {
		outline: 3px solid var(--blue);
	}
	.line {
		display: flex;
		align-items: flex-end;
		gap: 4px;
	}
	textarea {
		flex: 1;
		min-width: 0;
		max-height: 34dvh;
		padding: 9px 10px;
		border: 0;
		outline: 0;
		resize: none;
		background: none;
		font-size: 16px;
		line-height: 22px;
	}
	textarea::placeholder {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	form:focus-within {
		box-shadow:
			0 0 0 1px var(--sec),
			0 6px 24px rgba(0, 0, 0, 0.12);
	}
	.attach {
		position: relative;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 5px;
		width: 40px;
		height: 40px;
		border-radius: 99px;
		cursor: pointer;
	}
	.attach:focus-within {
		outline: 3px solid color-mix(in srgb, var(--blue) 65%, transparent);
	}
	.hash {
		flex: none;
		width: 34px;
		padding: 0;
		border: 0;
		background: none;
		color: var(--sec);
		font-size: 20px;
	}
	.next {
		display: flex;
		gap: 8px;
		margin-bottom: 8px;
		padding: 2px 16px;
		overflow-x: auto;
		scrollbar-width: none;
	}
	.next button {
		flex: none;
		max-width: 78vw;
		min-height: 36px;
		padding: 7px 14px;
		border: 0;
		border-radius: 18px;
		background: var(--glass);
		-webkit-backdrop-filter: blur(20px) saturate(1.6);
		backdrop-filter: blur(20px) saturate(1.6);
		box-shadow: 0 0 0 0.5px var(--line);
		font-size: 15px;
		line-height: 20px;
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
		background: var(--ink);
		color: var(--onink);
	}
	.send:disabled {
		opacity: 0.3;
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
		padding: 4px 4px 4px 10px;
		border-radius: 10px;
		background: var(--fill);
		font-size: 13px;
	}
	li button {
		display: flex;
		padding: 5px;
		border: 0;
		background: none;
	}
	:global([data-ui='pad']) form {
		width: calc(100% - 32px);
		max-width: 720px;
		margin-inline: auto;
	}
	:global([data-ui='mac']) form {
		width: calc(100% - 48px);
		max-width: 632px;
		margin: 12px auto 16px;
		padding: 0;
		border-radius: 10px;
		background: var(--ctl);
		-webkit-backdrop-filter: none;
		backdrop-filter: none;
	}
	:global([data-ui='pad']) .next {
		width: calc(100% - 32px);
		max-width: 720px;
		margin-inline: auto;
		padding-inline: 2px;
	}
	:global([data-ui='mac']) .next {
		flex-wrap: wrap;
		gap: 6px;
		width: calc(100% - 48px);
		max-width: 632px;
		margin: 10px auto -4px;
		padding: 1px;
	}
	:global([data-ui='mac']) .next button {
		max-width: 100%;
		min-height: 26px;
		padding: 4px 10px;
		border-radius: 8px;
		background: var(--ctl);
		font-size: 13px;
		line-height: 18px;
	}
	:global([data-ui='mac']) .hash {
		color: inherit;
		font-size: 13px;
	}
	:global([data-ui='mac']) textarea {
		min-height: 48px;
		padding: 10px 12px;
		font-size: 13px;
		line-height: 18px;
	}
	:global([data-ui='mac']) .tools {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 0 8px 8px;
	}
	:global([data-ui='mac']) .attach {
		width: auto;
		height: 24px;
		padding: 0 6px;
		border-radius: 6px;
	}
	@media (hover: hover) {
		:global([data-ui='mac']) .attach:hover,
		:global([data-ui='mac']) .next button:hover {
			background: var(--fill);
		}
	}
</style>
