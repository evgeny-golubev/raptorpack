// The prompts in Apple Notes: a note each in the folder Prompts, whose first
// line is the title. notes.go runs it as `osascript -l JavaScript - ARGS` with
// this text on standard input, so that the user's words come only as arguments:
//   list [--if-running]
//   add TITLE TEXT
//   edit ID TITLE TEXT
//   delete ID
// Each prints {"prompts": [{id, title, text}]} as they are afterwards, or
// {"error"}, with "access" when macOS doesn't let us control Notes. With
// --if-running and without Notes open it prints {"closed": true}.
const FOLDER = "Prompts";
const NO_ACCESS = -1743;

function folder(notes) {
  const own = notes.defaultAccount.folders;
  const find = (all) => all.whose({ name: FOLDER })()[0];
  const found = find(own) || find(notes.folders);
  if (found) return found;
  own.push(notes.Folder({ name: FOLDER }));
  return find(own);
}

function list(from) {
  const ids = from.notes.id();
  const locked = from.notes.passwordProtected();
  const prompts = [];
  ids.forEach((id, i) => {
    if (locked[i]) return;
    const lines = (from.notes.byId(id).plaintext() || "")
      .replace(/\u2028|\r\n?/g, "\n").replace(/\u00a0/g, " ").replace(/\ufffc/g, "")
      .replace(/^\s*\n/, "").split("\n");
    const title = lines[0].trim();
    const text = lines.slice(1).join("\n").replace(/^(\s*\n)+/, "").trimEnd();
    if (title) prompts.push({ id: id, title: title, text: text || title });
  });
  return prompts;
}

function html(title, text) {
  const line = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
    .replace(/\t/g, "    ").replace(/^ | (?= )/g, "&nbsp;") || "<br>";
  return "<div><h1>" + line(title) + "</h1></div>" + text.split("\n").map((s) => "<div>" + line(s) + "</div>").join("");
}

/** The note, only one of our folder. */
function note(from, id) {
  if (!from.notes.id().includes(id)) throw new Error("That prompt isn't in the folder " + FOLDER + " of Notes any more");
  return from.notes.byId(id);
}

function main(notes, argv) {
  try {
    if (argv[1] === "--if-running" && !notes.running()) return JSON.stringify({ closed: true });
    const from = folder(notes);
    if (argv[0] === "add") {
      from.notes.push(notes.Note({ body: html(argv[1], argv[2]) }));
    } else if (argv[0] === "edit") {
      const old = note(from, argv[1]);
      if (old.attachments.length > 0) throw new Error("That note has attachments, which an edit here would drop: edit it in Notes");
      old.body = html(argv[2], argv[3]);
    } else if (argv[0] === "delete") {
      notes.delete(note(from, argv[1]));
    }
    return JSON.stringify({ prompts: list(from) });
  } catch (error) {
    return JSON.stringify({ error: String(error.message), access: error.errorNumber === NO_ACCESS });
  }
}

function run(argv) {
  return main(Application("Notes"), argv);
}
