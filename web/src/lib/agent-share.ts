import { basePath } from "./base-path";

export interface AgentShareTarget {
  kind: "file" | "directory";
  path: string;
}

function shellQuote(value: string): string {
  return `'${value.replaceAll("'", "'\\''")}'`;
}

// The browser knows the server URL and the virtual document key, but only
// the receiving CLI knows which profile (and credential) matches that URL.
export function agentInstructions(
  target: AgentShareTarget,
  authenticated: boolean,
): string {
  const server = window.location.origin + basePath;
  const tokenFlag = authenticated ? " --token-env M2H_WIKI_TOKEN" : "";
  const { path } = target;
  // Remote lists span all permitted roots. Match the literal prefix with
  // its trailing slash because --glob is available only for local files.
  const folder = target.kind === "directory";
  return [
    folder
      ? `请列出云端文件夹中的文档，只保留 files 中以 ${JSON.stringify(path + "/")} 开头的路径。`
      : "请用 m2h CLI 读取云端文档的 Markdown 原文。",
    folder
      ? "m2h kb list --remote wiki --format json"
      : `m2h kb read --remote wiki ${path.startsWith("-") ? "-- " : ""}${shellQuote(path)}`,
    "",
    "执行前，用 m2h remote list --format json 核对下方服务地址。",
    "将 wiki 换成匹配的连接名。若未配置，请经授权后用未占用的名称添加连接。",
    `m2h remote add wiki ${shellQuote(server)}${tokenFlag}`,
  ].join("\n");
}
