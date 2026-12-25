"use strict";
const $ = (id) => document.getElementById(id);
const icons = {
  plus: "M12 5v14M5 12h14",
  trash: "M3 6h18M9 6V3h6v3m-10 0 1 14q0 1 1 1h10q1 0 1-1l1-14M10 10v7m4-7v7",
  close: "m6 6 12 12M18 6 6 18",
  menu: "M3 5h18M3 12h18M3 19h18",
  search: "M18 10a7.5 7.5 0 1 1-15 0 7.5 7.5 0 0 1 15 0ZM16 16l5 5",
  refresh: "M3 11a9 9 0 0 1 16-5l2 3m0-6v6h-6M21 13a9 9 0 0 1-16 5l-2-3m0 6v-6h6",
  play: "M6 3l14 9-14 9Z",
  copy: "M9 9H21V21H9ZM15 5V3H3v12h2",
  layers: "m2 7 10-5 10 5-10 5ZM2 12l10 5 10-5M2 17l10 5 10-5",
  report: "M3 3v18h18M8 16v-5m5 5V5m5 11V8",
  chat: "M6 19l-3 3V6q0-3 3-3h12q3 0 3 3v10q0 3-3 3ZM8 9h8m-8 4h5",
  globe: "M21.5 12a9.5 9.5 0 1 1-19 0 9.5 9.5 0 1 1 19 0ZM3 12h18M12 2q-8 10 0 20 8-10 0-20Z",
  bolt: "M14 2 4 14h7l-1 8 10-12h-7Z",
  send: "M3 3l19 9-19 9 3-9ZM6 12h15",
  summary: "M5 2h10l4 4v16H5ZM9 10h6m-6 4h6m-6 4h3",
  tool: "M8 4v6m8-6v6M5 10h14v2a7 7 0 0 1-14 0ZM12 19v3",
  arrow: "m9 6 6 6-6 6",
};
function el(tag, cls = "", text = "") {
  const node = document.createElement(tag);
  node.className = cls;
  node.textContent = text;
  return node;
}
function icon(name) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("class", "icon");
  const path = document.createElementNS(svg.namespaceURI, "path");
  path.setAttribute("d", icons[name]);
  svg.append(path);
  return svg;
}
document.querySelectorAll("[data-icon]").forEach((node) => node.prepend(icon(node.dataset.icon)));
const bot = document.querySelector(".bot");
bot.innerHTML =
  '<svg viewBox="0 0 44 44" aria-hidden="true"><rect width="44" height="44" rx="14" fill="#e9ecff"/><path d="M22 15V9" stroke="#555bdf" stroke-width="2.5"/><circle fill="#535de4" cx="22" cy="9" r="2.5"/><rect x="6" y="21" width="32" height="8" rx="3" fill="#9ba3fb"/><rect x="9" y="14" width="26" height="20" rx="8" fill="#535de4"/><rect x="15" y="20" width="3.8" height="6" rx="2" fill="white"/><rect x="25" y="20" width="3.8" height="6" rx="2" fill="white"/><path d="M20 29q2 1.7 4 0" stroke="white" stroke-width="1.4" fill="none" stroke-linecap="round"/></svg>';

let sessions = [],
  current = null,
  busy = false;
const drafts = new Map();
const question = $("question");
function notice(text = "") {
  $("notice").hidden = !text;
  $("notice").textContent = text;
}
function syncInput() {
  question.style.height = "auto";
  question.style.height = question.scrollHeight + "px";
  $("send").disabled = busy || !current || !question.value.trim();
}
function setBusy(value) {
  busy = value;
  question.disabled = busy || !current;
  $("new").disabled = $("refresh").disabled = busy;
  document.querySelectorAll("#sessions button,#suggestions button").forEach((b) => (b.disabled = busy));
  syncInput();
}
function closePanels() {
  document.body.classList.remove("details", "history");
  $("modal").close();
}
$("scrim").onclick = closePanels;
document.querySelectorAll(".close").forEach((b) => (b.onclick = closePanels));
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") closePanels();
});
$("menu").onclick = () => document.body.classList.add("history");
$("inspect").onclick = () => document.body.classList.add("details");
$("copy").onclick = async () => {
  const id = current.ID;
  try {
    await navigator.clipboard.writeText(id);
    if (current.ID === id) notice("已复制会话 ID");
  } catch {
    notice("会话 ID 为 " + id);
  }
};
function sessionList() {
  const query = $("filter").value.trim().toLowerCase();
  const list = $("sessions");
  list.replaceChildren();
  const items = [...sessions];
  for (const [ID, text] of drafts) {
    if (text && !sessions.some((s) => s.ID === ID)) items.unshift({ ID, Title: "新对话" });
  }
  for (const item of items) {
    if (!(item.Title + " " + item.ID).toLowerCase().includes(query)) continue;
    const button = el("button", "session");
    button.disabled = busy;
    button.classList.toggle("active", item.ID === current?.ID);
    button.title = item.Title + " · " + item.ID;
    const label = el("div");
    label.append(
      el("b", "", item.Title || "未命名会话"),
      el(
        "small",
        "",
        (drafts.get(item.ID) ? "草稿 · " : "") +
          (item.Updated && item.Updated !== "-" ? item.Updated : item.ID),
      ),
    );
    button.append(icon("chat"), label);
    button.onclick = () => openSession(item.ID);
    const remove = el("button", "square remove-session");
    remove.title = item.LastSeq ? "删除对话" : "删除草稿";
    remove.setAttribute("aria-label", remove.title + " · " + (item.Title || item.ID));
    remove.disabled = busy;
    remove.append(icon("trash"));
    remove.onclick = () => confirmDelete(item);
    const row = el("div", "session-row");
    row.append(button, remove);
    list.append(row);
  }
  $("count").textContent = list.childElementCount;
  if (!list.children.length)
    list.append(el("p", "empty", query ? "没有匹配的会话" : "发送第一条消息后，会话会出现在这里。"));
}
$("filter").oninput = sessionList;

$("cancelDelete").onclick = () => $("deleteDialog").close();
function confirmDelete(item) {
  const draftOnly = !item.LastSeq;
  $("deleteTitle").textContent = draftOnly ? "删除这份草稿？" : "删除这段对话？";
  $("deleteName").textContent = item.Title || "未命名会话";
  $("deleteID").textContent = item.ID;
  $("deleteWarning").textContent = draftOnly
    ? "此页中尚未发送的草稿将被清除，无法撤销。"
    : "将永久删除这段对话的标题、所有消息、工具调用记录、摘要和本页草稿。终端也将无法恢复这段对话。";
  $("confirmDelete").onclick = () => deleteSession(item);
  $("deleteDialog").showModal();
}
async function deleteSession({ ID, LastSeq }) {
  if (busy) return;
  $("deleteDialog").close();
  setBusy(true);
  notice();
  try {
    if (LastSeq) {
      await request("/api/session", {
        method: "DELETE",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ ID, LastSeq }),
      });
    }
    drafts.delete(ID);
    sessions = sessions.filter((s) => s.ID !== ID);
    sessionList();
    if (current?.ID === ID) {
      closePanels();
      $("detail").replaceChildren();
      render({ session: null, messages: [], model: $("model").textContent });
      await load("");
    }
    notice(LastSeq ? "已删除对话及其全部记录。" : "已删除草稿。");
  } catch (err) {
    closePanels();
    notice(err.message);
  } finally {
    setBusy(false);
  }
}

async function request(url, options) {
  let res;
  try {
    res = await fetch(url, options);
  } catch {
    throw new Error("无法连接本机服务，请确认已运行 go run ./cmd/demo。");
  }
  if (!res.ok) throw new Error((await res.json().catch(() => null))?.error || "请求失败，请稍后刷新。");
  return res;
}
async function refreshList() {
  try {
    sessions = await (await request("/api/sessions")).json();
    $("connection").className = "online";
    $("connection").textContent = "已连接";
  } catch (err) {
    $("connection").className = "error";
    $("connection").textContent = "连接异常";
    notice(err.message);
  }
  sessionList();
}

function renderUsage(status, lastUsage) {
  const box = $("usage");
  box.replaceChildren();
  if (!status) {
    box.textContent = "暂时无法读取用量";
    return;
  }
  const { Usage: u, Budget: b } = status;
  const limit = b.ContextWindow - b.MaxOutputTokens - b.ReservedTokens;
  const used = u.TotalTokens,
    ratio = used / limit;
  const target = b.TargetRatio,
    threshold = b.CompressionThreshold;
  const fmt = (n) => n.toLocaleString("en-US");
  const pct = (n) => Math.round(n * 100) + "%";
  const line = el("div", "row numline");
  line.append(
    el("b", "percent", (ratio * 100).toFixed(1) + "%"),
    el("span", "", fmt(used) + " / " + fmt(limit) + " tokens"),
  );
  const meter = el("div", "meter");
  const amber = "#bf7b13",
    red = "#da5946";
  for (let i = 0; i < 40; i++) {
    const cell = el("div", "cell");
    cell.style.setProperty("--pct", pct(Math.max(0, Math.min(1, ratio * 40 - i))));
    cell.style.setProperty("--color", i / 40 >= threshold ? red : i / 40 >= target ? amber : "#5863e6");
    meter.append(cell);
  }
  for (const [value, color] of [
    [target, amber],
    [threshold, red],
  ]) {
    const mark = el("div", "mark");
    mark.style.setProperty("--x", pct(value));
    mark.style.color = color;
    mark.append(el("span", "", pct(value)));
    meter.append(mark);
  }
  box.append(
    line,
    meter,
    el(
      "p",
      "explain",
      used > limit
        ? "已超过输入预算 " + fmt(used - limit) + " tokens。此处包含刚生成的回复，下一轮发送前会先压缩历史。"
        : "压缩目标 " + pct(target) + " · 触发线 " + pct(threshold) + "。下一轮会连同新问题一起检查。",
    ),
  );
  for (const [name, n] of [
    ["消息与提示词", u.MessageTokens],
    ["工具定义", u.ToolTokens],
    ["剩余空间", Math.max(0, limit - used)],
  ]) {
    const row = el("div", "row metric" + (name === "消息与提示词" ? " first" : ""), name);
    row.append(el("b", "", fmt(n)));
    box.append(row);
  }
  if (lastUsage) {
    box.append(el("p", "explain",
      "上次生成最终回复时，模型实际输入 " + fmt(lastUsage.input) + "，输出 " + fmt(lastUsage.output) + " tokens。"));
  }
}
const toolLabel = (name) => ({ get_learning_report: "查询学习报告", web_search: "联网搜索" })[name] || name;
function parse(text) {
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}
function showTool(call, result, ref) {
  $("modalTitle").textContent = toolLabel(call.name);
  $("detail").replaceChildren();
  if (ref) $("detail").append(el("small", "", "原文引用 " + ref));
  for (const [title, raw] of [
    ["调用参数", call.arguments],
    ["返回结果", result],
  ]) {
    const data = parse(raw);
    $("detail").append(
      el("h3", "", title),
      el("pre", "", typeof data === "string" ? data : JSON.stringify(data, null, 2)),
    );
  }
  $("modal").showModal();
}
function reportCard(report) {
  for (const exam of report?.exams || []) {
    if (!exam.scores) continue;
    const card = el("div", "report");
    const scores = el("div", "scores");
    Object.entries(exam.scores).forEach(([subject, n], i) => {
      const score = el("div", "score"),
        bar = el("i");
      bar.style.setProperty("--pct", Math.max(0, Math.min(100, n)) + "%");
      bar.style.setProperty("--color", ["#5964e8", "#13aa91", "#eb9c32"][i % 3]);
      score.append(el("b", "", n), el("small", "", subject), bar);
      scores.append(score);
    });
    card.append(
      el("h3", "", report.name + " · " + exam.period + "成绩"),
      scores,
      el("small", "", exam.comment),
    );
    $("thread").append(card);
  }
}
function renderTool(call, result, turn, ref) {
  const name = toolLabel(call.name);
  const button = el("button", "tool", name);
  button.prepend(icon(call.name === "web_search" ? "globe" : "report"));
  button.append(el("span", "ok", "查看结果"), icon("arrow"));
  const item = el("button", "toolrow", "第 " + turn + " 轮 · " + name);
  item.append(icon("arrow"));
  item.onclick = button.onclick = () => showTool(call, result, ref);
  $("tools").prepend(item);
  $("thread").append(button);
  if (call.name === "get_learning_report") reportCard(parse(result)?.report);
}
// 只渲染简单的粗体和 HTTP(S) 链接，模型输出始终作为文本处理。
function reply(node, text) {
  node.className = "reply";
  node.replaceChildren();
  let start = 0;
  for (const m of text.matchAll(/\*\*([^*\n]+)\*\*|\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\)/g)) {
    node.append(text.slice(start, m.index));
    if (m[1]) node.append(el("strong", "", m[1]));
    else {
      const a = el("a", "", m[2]);
      a.href = m[3];
      a.target = "_blank";
      a.rel = "noopener noreferrer";
      node.append(a);
    }
    start = m.index + m[0].length;
  }
  node.append(text.slice(start));
}
function assistant() {
  const row = el("div", "assistant"),
    body = el("div"),
    text = el("div", "wait", "正在思考…");
  const avatar = bot.cloneNode(true);
  avatar.className = "bot";
  body.append(el("b", "", "家庭教育助手"), text);
  row.append(avatar, body);
  $("thread").append(row);
  return text;
}
function bottom() {
  $("scroll").scrollTop = $("scroll").scrollHeight;
}
function render({ session, messages, status, summary, model, lastUsage }) {
  current = session;
  $("title").textContent = session?.Title || "新对话";
  $("sessionID").textContent = session?.ID || "暂无会话";
  $("copy").disabled = !session;
  $("model").textContent = model;
  $("thread").replaceChildren();
  $("tools").replaceChildren();
  $("welcome").hidden = messages.length > 0;
  let turn = 0;
  const calls = new Map();
  for (const msg of messages) {
    if (msg.role === "user") {
      turn++;
      calls.clear();
      $("thread").append(el("div", "user", msg.content));
    } else if (msg.role === "assistant") {
      for (const call of msg.calls || []) calls.set(call.id, call.function);
      if (msg.content) reply(assistant(), msg.content);
    } else if (msg.role === "tool" && calls.has(msg.toolID)) {
      renderTool(calls.get(msg.toolID), msg.content, turn, msg.resultRef);
    }
  }
  const count = $("tools").childElementCount;
  $("toolCount").textContent = count + " 次";
  if (!count) $("tools").append(el("div", "empty", "本次会话还没有调用工具。"));
  $("hint").textContent = "已完成 " + turn + " 轮对话";
  $("hint").prepend(icon("bolt"));
  renderUsage(status, lastUsage);
  $("revision").textContent = summary ? "第 " + summary.Revision + " 版" : "";
  $("summary").replaceChildren(
    summary ? el("p", "", summary.Text) : el("div", "empty", "首次压缩后，累积摘要会显示在这里。"),
  );
  if (summary) $("summary").append(el("small", "", "已覆盖至第 " + summary.CoveredThroughSeq + " 条消息"));
  question.value = drafts.get(session?.ID) || "";
  history.replaceState(null, "", session ? "?session=" + encodeURIComponent(session.ID) : "/");
  sessionList();
  bottom();
}
async function load(id) {
  render(await (await request("/api/session?id=" + encodeURIComponent(id))).json());
}
async function openSession(id = "", refresh = false) {
  if (busy) return;
  if (current) {
    if (question.value.trim()) drafts.set(current.ID, question.value);
    else drafts.delete(current.ID);
  }
  closePanels();
  setBusy(true);
  notice();
  try {
    if (refresh) await refreshList();
    await load(id);
  } catch (err) {
    notice(err.message);
  } finally {
    setBusy(false);
  }
}
$("new").onclick = () => {
  $("filter").value = "";
  openSession();
};
$("refresh").onclick = () => openSession(current?.ID, true);
question.oninput = syncInput;
question.onkeydown = (e) => {
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
    e.preventDefault();
    $("compose").requestSubmit();
  }
};
document.querySelectorAll("#suggestions button").forEach(
  (b) =>
    (b.onclick = () => {
      question.value = b.querySelector("small").textContent;
      syncInput();
      question.focus();
    }),
);

async function stream(input, handle) {
  const res = await request("/api/chat", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
  });
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buffer = "";
  while (true) {
    const { value, done } = await reader.read();
    if (done) throw new Error("连接中断，请刷新会话确认消息是否已保存。");
    const lines = (buffer + value).split("\n");
    buffer = lines.pop();
    for (const line of lines) {
      const event = JSON.parse(line);
      if (event.type === "error") throw new Error(event.text);
      if (event.type === "done") return;
      handle(event);
    }
  }
}
$("compose").onsubmit = async (e) => {
  e.preventDefault();
  const text = question.value.trim();
  if (busy || !current || !text) return;
  const { ID, LastSeq } = current;
  if (text === "/status") {
    question.value = "";
    await openSession(ID, true);
    $("inspect").click();
    return;
  }
  notice();
  setBusy(true);
  question.value = "";
  syncInput();
  $("welcome").hidden = true;
  $("thread").append(el("div", "user", text));
  const pending = assistant();
  bottom();
  let saved = false;
  let sendError = "";
  try {
    await stream({ ID, Question: text, LastSeq }, (event) => {
      if (event.type === "tool") pending.textContent = "正在" + toolLabel(event.text) + "…";
      if (event.type === "warning") notice(event.text);
      if (event.type === "answer") {
        saved = true;
        reply(pending, event.text);
        bottom();
      }
    });
  } catch (err) {
    sendError = err.message;
    notice(sendError);
    if (!saved) {
      drafts.set(ID, text);
      question.value = text;
      pending.className = "reply";
      pending.textContent = "未收到完整回复。";
    }
  } finally {
    if (saved) drafts.delete(ID);
    await refreshList();
    try {
      await load(ID);
    } catch (err) {
      notice("无法同步最新记录，请刷新会话后再发送。");
    }
    // 同步列表或历史也可能失败，保留最先发生的发送错误。
    if (sendError) notice(sendError);
    setBusy(false);
    question.focus();
  }
};
if (location.protocol === "file:") {
  notice("请在 agent-lab 目录运行 go run ./cmd/demo，然后打开 ");
  const link = el("a", "", "http://127.0.0.1:8088");
  link.href = link.textContent;
  $("notice").append(link);
  setBusy(true);
} else {
  openSession(new URLSearchParams(location.search).get("session") || "", true);
}
