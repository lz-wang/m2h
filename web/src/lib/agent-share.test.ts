import { expect, it } from "vitest";
import { agentInstructions } from "./agent-share";

it("uses the remote virtual key as a single shell argument, without browser credentials or UI state", () => {
  const prompt = agentInstructions(
    { kind: "file", path: "r1/笔记/it's $(date) #%25.md" },
    true,
  );
  expect(prompt).toContain("m2h remote list --format json");
  expect(prompt).toContain(
    "m2h remote add wiki 'http://localhost' --token-env M2H_WIKI_TOKEN",
  );
  expect(prompt).toContain(
    "m2h kb read --remote wiki 'r1/笔记/it'\\''s $(date) #%25.md'",
  );
  expect(prompt).not.toMatch(/Bearer|--root|--glob|--hidden|--depth/);
});

it("omits the credential option on anonymous services and protects option-like file names", () => {
  const prompt = agentInstructions({ kind: "file", path: "--help.md" }, false);
  expect(prompt).toContain("m2h remote add wiki 'http://localhost'");
  expect(prompt).not.toContain("--token-env");
  expect(prompt).toContain("m2h kb read --remote wiki -- '--help.md'");
});

it.each(["r1", "r1/文档/[a]*?{b,c}", 'a/"quoted"'])(
  "identifies the remote folder %s by a literal, slash-terminated prefix",
  (path) => {
    const prompt = agentInstructions({ kind: "directory", path }, true);
    expect(prompt).toContain(JSON.stringify(path + "/"));
    expect(prompt).toContain("m2h kb list --remote wiki --format json");
    expect(prompt).not.toMatch(/--root|--glob|kb read/);
  },
);
