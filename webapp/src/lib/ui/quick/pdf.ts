import * as pdfjs from 'pdfjs-dist/legacy/build/pdf.mjs';
import worker from 'pdfjs-dist/legacy/build/pdf.worker.min.mjs?url';

// Only Pdf.svelte imports this, and that is loaded when somebody opens a PDF. The legacy
// build is the one that runs on iPhones with an iOS from the last few years.
pdfjs.GlobalWorkerOptions.workerSrc = worker;

// vite.config.ts puts the files there.
const DATA = import.meta.env.DEV ? '/node_modules/pdfjs-dist/' : `/_app/immutable/pdfjs-${pdfjs.version}/`;

/** Opens a PDF that somebody else wrote. Nothing in it can act: scripts, forms, and XFA
 * need parts of PDF.js that are not in this app, which draws pages, text, and links. */
export const openPDF = (data: ArrayBuffer) =>
	pdfjs.getDocument({
		data,
		enableXfa: false,
		cMapUrl: DATA + 'cmaps/',
		standardFontDataUrl: DATA + 'standard_fonts/',
		wasmUrl: DATA + 'wasm/',
		iccUrl: DATA + 'iccs/',
		// A picture past this would take all the memory that iOS gives a page.
		maxImageSize: 80_000_000,
		verbosity: pdfjs.VerbosityLevel.ERRORS
	});

export const { TextLayer, PasswordResponses, AnnotationMode } = pdfjs;
export type { PDFDocumentProxy, PDFPageProxy, RenderTask } from 'pdfjs-dist';
