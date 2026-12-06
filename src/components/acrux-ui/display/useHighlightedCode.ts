import type { MaybeRefOrGetter } from "vue";
import type { CodeHighlighter, HighlightedToken } from "./code-highlight";
import { computedAsync } from "@vueuse/core";
import { computed, toValue } from "vue";

interface LoadedHighlighter {
  language: string;
  highlighter: CodeHighlighter;
}

function plainLines(code: string): HighlightedToken[][] {
  return code.split("\n").map((line) => line ? [{ content: line }] : []);
}

/** Load a grammar reactively, then synchronously tokenize the latest value. */
export function useHighlightedCode(
  value: MaybeRefOrGetter<string>,
  language: MaybeRefOrGetter<string | undefined>,
) {
  const loaded = computedAsync<LoadedHighlighter | null>(async () => {
    const requested = toValue(language)?.toLowerCase();
    if (!requested || typeof window === "undefined") return null;

    try {
      // Plain CodeBlocks do not download Shiki or any grammar.
      const { loadHighlighter } = await import("./code-highlight");
      const highlighter = await loadHighlighter(requested);
      return highlighter ? { language: requested, highlighter } : null;
    } catch {
      return null;
    }
  }, null);

  return computed<HighlightedToken[][]>(() => {
    const raw = toValue(value);
    // A final newline terminates the last line; it is not another empty line.
    const code = raw.endsWith("\n") ? raw.slice(0, -1) : raw;
    const requested = toValue(language)?.toLowerCase();
    const current = loaded.value;

    if (!current || current.language !== requested) return plainLines(code);

    try {
      return current.highlighter.highlight(code);
    } catch {
      return plainLines(code);
    }
  });
}
