/** Quote one POSIX shell word without changing the URL inside it. */
export function shellQuote(value: string): string {
  return `'${value.replaceAll("'", `'"'"'`)}'`;
}

/** Resolve a parser-approved relative entry against the displayed directory. */
export function directoryEntryUrl(
  directoryPath: string,
  href: string,
  origin = window.location.origin,
): string {
  const basePath = directoryPath.endsWith("/") ? directoryPath : `${directoryPath}/`;
  return new URL(href, `${origin}${basePath}`).href;
}

export function downloadCommands(url: string) {
  const target = shellQuote(url);
  return {
    wget: `wget ${target}`,
    curl: `curl -LO ${target}`,
    axel: `axel -n 4 ${target}`,
  };
}
