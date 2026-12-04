import hljs from "highlight.js/lib/core";
import bash from "highlight.js/lib/languages/bash";

hljs.registerLanguage("bash", bash);

/** Highlight.js escapes source text before adding its token spans. */
export function highlightBash(value: string): string {
  return hljs.highlight(value, { language: "bash" }).value;
}
