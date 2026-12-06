import type { HighlighterCore } from "shiki/core";
import { createHighlighterCore } from "shiki/core";
import { createJavaScriptRegexEngine } from "shiki/engine/javascript";

export interface HighlightedToken {
  content: string;
  htmlStyle?: Record<string, string>;
}

// Keep this list explicit: every grammar is a separate, first-use-only chunk.
const languages = {
  bash: () => import("shiki/langs/shellscript.mjs"),
  json: () => import("shiki/langs/json.mjs"),
  yaml: () => import("shiki/langs/yaml.mjs"),
};

const aliases: Record<string, keyof typeof languages> = {
  sh: "bash",
  shell: "bash",
  shellscript: "bash",
  yml: "yaml",
  zsh: "bash",
};

let highlighter: Promise<HighlighterCore> | undefined;

function getHighlighter() {
  highlighter ??= createHighlighterCore({
    themes: [
      import("shiki/themes/github-light.mjs"),
      import("shiki/themes/github-dark.mjs"),
    ],
    langs: [],
    engine: createJavaScriptRegexEngine({ forgiving: true }),
  });
  return highlighter;
}

function getLanguage(language: string) {
  const name = language.toLowerCase();
  if (name in languages) return name as keyof typeof languages;
  return aliases[name] ?? null;
}

/** Load a supported grammar on demand, or return null for plain-text output. */
export async function loadHighlighter(language: string) {
  const lang = getLanguage(language);
  if (!lang) return null;

  const shiki = await getHighlighter();
  if (!shiki.getLoadedLanguages().includes(lang)) {
    await shiki.loadLanguage(languages[lang]);
  }

  return {
    highlight(code: string): HighlightedToken[][] {
      return shiki.codeToTokens(code, {
        lang,
        themes: { light: "github-light", dark: "github-dark" },
        defaultColor: false,
      }).tokens.map((line) =>
        line.map((token) => ({
          content: token.content,
          htmlStyle: token.htmlStyle as Record<string, string> | undefined,
        })),
      );
    },
  };
}

export type CodeHighlighter = NonNullable<Awaited<ReturnType<typeof loadHighlighter>>>;

/** Highlight complete code without coupling consumers to the Vue composable. */
export async function highlightCode(code: string, language: string) {
  const highlighter = await loadHighlighter(language);
  return highlighter?.highlight(code) ?? null;
}
