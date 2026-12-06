import { describe, expect, it } from "vitest";
import { directoryEntryUrl, downloadCommands, shellQuote } from "./download-commands";

describe("directory download commands", () => {
  it("resolves entries against the current directory and origin", () => {
    expect(directoryEntryUrl("/debian/dists/stable", "main/file.deb", "https://relay.example"))
      .toBe("https://relay.example/debian/dists/stable/main/file.deb");
  });

  it("uses the selected tools, four axel threads and POSIX quoting", () => {
    const url = "https://mirs.uk/debian/pool/it's fine.deb";
    expect(downloadCommands(url)).toEqual({
      wget: `wget 'https://mirs.uk/debian/pool/it'"'"'s fine.deb'`,
      curl: `curl -LO 'https://mirs.uk/debian/pool/it'"'"'s fine.deb'`,
      axel: `axel -n 4 'https://mirs.uk/debian/pool/it'"'"'s fine.deb'`,
    });
  });

  it("quotes empty and newline-containing words without executing their contents", () => {
    expect(shellQuote("")).toBe("''");
    expect(shellQuote("x\n$(touch nope)")).toBe("'x\n$(touch nope)'");
  });
});
