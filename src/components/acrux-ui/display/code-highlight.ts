import type { HighlighterCore } from "shiki/core";
import { createHighlighterCore } from "shiki/core";
import { createJavaScriptRegexEngine } from "shiki/engine/javascript";
import { resolveCodeLanguage } from "./code-languages";

export interface HighlightedToken {
  content: string;
  htmlStyle?: Record<string, string>;
}

let highlighter: Promise<HighlighterCore> | undefined;

async function getHighlighter() {
  highlighter ??= createHighlighterCore({
    themes: [import("shiki/themes/github-light.mjs"), import("shiki/themes/github-dark.mjs")],
    langs: [],
    engine: createJavaScriptRegexEngine({ forgiving: true }),
  });

  try {
    return await highlighter;
  } catch (error) {
    highlighter = undefined;
    throw error;
  }
}

/** Load a registered grammar on demand, or return null for plain-text output. */
export async function loadHighlighter(language: string) {
  const resolved = resolveCodeLanguage(language);
  if (!resolved) return null;

  const shiki = await getHighlighter();
  if (!shiki.getLoadedLanguages().includes(resolved.name)) {
    await shiki.loadLanguage(resolved.load);
  }

  return {
    highlight(code: string): HighlightedToken[][] {
      return shiki
        .codeToTokens(code, {
          lang: resolved.name,
          themes: { light: "github-light", dark: "github-dark" },
          defaultColor: false,
        })
        .tokens.map((line) =>
          line.map((token) => ({
            content: token.content,
            htmlStyle: token.htmlStyle as Record<string, string> | undefined,
          })),
        );
    },
  };
}

export type CodeHighlighter = NonNullable<Awaited<ReturnType<typeof loadHighlighter>>>;

/** Highlight complete code without coupling tests to the Vue composable. */
export async function highlightCode(code: string, language: string) {
  const highlighter = await loadHighlighter(language);
  return highlighter?.highlight(code) ?? null;
}
