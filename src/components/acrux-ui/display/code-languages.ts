import type { DynamicImportLanguageRegistration } from "shiki/core";

export type CodeLanguageLoader = DynamicImportLanguageRegistration;

export interface ResolvedCodeLanguage {
  name: string;
  load: CodeLanguageLoader;
}

const languages = new Map<string, CodeLanguageLoader>();
const aliases = new Map<string, string>();

function normalize(name: string) {
  return name.trim().toLowerCase();
}

/** Register a lazy Shiki grammar without exposing the highlighter instance. */
export function registerCodeLanguage(name: string, load: CodeLanguageLoader, aliasList: string[] = []) {
  const canonical = normalize(name);
  const names = [...new Set([canonical, ...aliasList.map(normalize)])];
  if (!canonical || names.some((item) => !item)) throw new Error("Code language names must not be empty");
  for (const item of names) {
    if (languages.has(item) || aliases.has(item)) throw new Error(`Code language "${item}" is already registered`);
  }

  languages.set(canonical, load);
  for (const alias of names.slice(1)) aliases.set(alias, canonical);
}

export function resolveCodeLanguage(language: string): ResolvedCodeLanguage | undefined {
  const requested = normalize(language);
  const name = aliases.get(requested) ?? requested;
  const load = languages.get(name);
  return load ? { name, load } : undefined;
}

registerCodeLanguage("bash", () => import("shiki/langs/shellscript.mjs"), ["sh", "shell", "shellscript", "zsh"]);
registerCodeLanguage("json", () => import("shiki/langs/json.mjs"));
registerCodeLanguage("yaml", () => import("shiki/langs/yaml.mjs"), ["yml"]);
registerCodeLanguage("markdown", () => import("shiki/langs/markdown.mjs"), ["md"]);
