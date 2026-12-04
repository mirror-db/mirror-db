type Node = () => string | null;

export const replace =
  (node: Node, searchValue: string | RegExp, replaceValue: string): Node =>
  () => {
    const content = node();
    return content === null ? null : content.replace(searchValue, replaceValue);
  };

// `${sudo(options.useSudo)}apt update` // noop -> sudoapt update
// sudo(options.useSudo) + `apt update` // noop -> sudoapt update
// Line(sudo(options.useSudo), "apt update") // right
export const sudo =
  (sudo: boolean | undefined): Node =>
  () =>
    sudo ? "sudo" : null;

// Block(Line(sudo(...), "install -m 0644 /dev/stdin /etc/docker/daemon.json <<EOF"), Json(obj), "EOF" )
export const json = (content: unknown) => JSON.stringify(content, undefined, 2);

// Line("npm add", boolArg("-D", opts.isDevDependencies), ...opts.packages)
export const boolArg =
  (key: string, value: boolean): Node =>
  () =>
    value ? key : null;

// Line("kubectl", optionalArg("--kubeconfig", opts.KubeConfigFile), "...")
export const optionalArg =
  (key: string, value: string | false | null = null, connector: " " | "=" = " ") =>
  () =>
    value ? `${key}${connector}${value}` : null;

const joinFactory =
  (separator: string) =>
  (lines: (Node | string)[]): Node =>
  () => {
    const parts = [];
    for (const line of lines) {
      const content = typeof line === "string" ? line : line();
      if (content === null) continue;
      parts.push(content);
    }
    return parts.length === 0 ? null : parts.join(separator);
  };

export const script = joinFactory("\n\n");
export const block = joinFactory("\n");

/** Render a complete script, with exactly one trailing newline when non-empty. */
export const render = (node: Node): string => {
  const content = node();
  return content === null || content === "" ? "" : content.replace(/\n*$/, "\n");
};

interface HeredocOptions {
  delimiter?: string;
  /** Set false to quote the delimiter and disable shell expansion. */
  expand?: boolean;
}

/** Attach a here-document body to a command without adding a blank body line. */
export const heredoc =
  (
    command: Node | string,
    content: Node | string,
    options: HeredocOptions = {},
  ): Node =>
  () => {
    const cmd = typeof command === "string" ? command : command();
    const body = typeof content === "string" ? content : content();
    if (cmd === null || body === null) return null;

    const delimiter = options.delimiter ?? "EOF";
    const marker = options.expand === false ? `'${delimiter}'` : delimiter;
    const opener = `${cmd} <<${marker}`;
    if (body === "") return `${opener}\n${delimiter}`;
    return `${opener}\n${body.replace(/\n*$/, "\n")}${delimiter}`;
  };

export const line =
  (nodes: (Node | string)[], opt?: { lineWidth?: number }): Node =>
  () => {
    const lineWidth = opt?.lineWidth ?? 80;
    const lines: string[] = [];
    let current = "";

    for (const node of nodes) {
      const content = typeof node === "string" ? node : node();
      if (content === null) continue;
      if (current === "") {
        current = content;
      } else if (current.length + content.length + 1 > lineWidth) {
        lines.push(current);
        current = content;
      } else {
        current += ` ${content}`;
      }
    }

    if (current !== "") lines.push(current);
    return lines.length ? lines.join(" \\\n  ") : null;
  };

line.nowrap = joinFactory(" ");
