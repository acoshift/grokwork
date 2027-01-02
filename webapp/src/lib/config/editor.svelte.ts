import { post } from '#lib/api.ts';
import type { Conf, FieldSpec, FormSpec } from './schema';

export type Values = Record<string, string | boolean>;

/** What is stored, as the fields show it. */
function storedValues(form: FormSpec, conf: Conf): Values {
	const out: Values = {};
	for (const f of form.fields) {
		const raw = f.from ? f.from(conf) : conf[f.key];
		if (f.type === 'toggle') out[f.key] = !!raw;
		else if (f.type === 'secret') out[f.key] = '';
		else if (Array.isArray(raw)) out[f.key] = raw.join('\n');
		else if (f.minutes) out[f.key] = raw ? String(Number(raw) / 60_000) : '';
		// Nothing typed means no limit, and the field says so.
		else if (f.type === 'number' && f.empty === 0 && raw === 0) out[f.key] = '';
		else out[f.key] = raw === undefined || raw === null ? '' : String(raw);
	}
	return out;
}

function read(f: FieldSpec, now: Values): unknown {
	const v = now[f.key];
	if (typeof v === 'boolean') return v;
	if (f.type === 'number' || f.type === 'percent') {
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

const idOf = (form: FormSpec) => form.id ?? form.action;

/** The forms on one screen of the settings. They share one Save. Only what was changed here
 * is kept, so a save from somewhere else still shows up in the other fields. */
export class Editor {
	#edits = $state<Record<string, Values>>({});
	#src: () => { conf: Conf | undefined; forms: FormSpec[]; project?: string; reload: () => Promise<unknown> };
	busy = $state(false);

	constructor(src: () => { conf: Conf | undefined; forms: FormSpec[]; project?: string; reload: () => Promise<unknown> }) {
		this.#src = src;
	}

	get conf(): Conf {
		return this.#src().conf ?? {};
	}
	stored = (form: FormSpec) => storedValues(form, this.conf);
	now = (form: FormSpec): Values => ({ ...this.stored(form), ...this.#edits[idOf(form)] });
	set = (form: FormSpec, key: string, value: string | boolean) => {
		this.#edits[idOf(form)] = { ...this.#edits[idOf(form)], [key]: value };
	};
	changed = (form: FormSpec) => {
		const edits = this.#edits[idOf(form)];
		if (!edits) return false;
		const was = this.stored(form);
		return form.fields.some((f) => f.key in edits && edits[f.key] !== was[f.key]);
	};
	dirty = $derived.by(() => this.#src().forms.some(this.changed));
	undo = () => {
		this.#edits = {};
	};

	#body(form: FormSpec): Conf {
		const { project } = this.#src();
		const body: Conf = { ...form.extra, ...(project ? { project } : {}) };
		const now = this.now(form);
		for (const f of form.fields) {
			const v = read(f, now);
			if (v !== undefined) body[f.key] = v;
		}
		return form.body?.(body) ?? body;
	}

	async #send(work: [FormSpec, Conf][]) {
		if (this.busy) return;
		this.busy = true;
		const sent: string[] = [];
		try {
			for (const [form, body] of work) {
				await post('/config/' + form.action, body);
				sent.push(idOf(form));
			}
		} finally {
			// The ones that were refused keep what was typed.
			if (sent.length) await this.#src().reload();
			for (const id of sent) delete this.#edits[id];
			this.busy = false;
		}
	}
	/** Nothing is sent when one of the forms has a value that cannot be right. */
	save = async () => this.#send(this.#src().forms.filter(this.changed).map((f) => [f, this.#body(f)]));
	/** Removes a stored secret, with the rest of its form as it is now. */
	clear = async (form: FormSpec, f: FieldSpec) => this.#send([[form, { ...this.#body(form), [f.clear!]: true }]]);
}
