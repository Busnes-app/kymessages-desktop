.pragma library
// Text and time helpers without any state.

function time(ms) { return Qt.formatTime(new Date(ms), Qt.locale().timeFormat(1)) }

function sameDay(a, b) { return new Date(a).toDateString() === new Date(b).toDateString() }

// Today as a time, this week as a weekday, else a date.
function when(ms) {
    const age = Date.now() - ms
    if (sameDay(ms, Date.now())) return time(ms)
    return age < 6 * 86400000 ? Qt.formatDate(new Date(ms), "ddd") : Qt.formatDate(new Date(ms), Qt.locale().dateFormat(1))
}

const escapes = { "&": "&amp;", "<": "&lt;", ">": "&gt;", "\"": "&quot;", "'": "&#39;" }
function escape(text) { return text.replace(/[&<>"']/g, c => escapes[c]) }

// A message's text as HTML in which only its own web addresses are links. Everything else is
// escaped, so a message can add no markup.
function linked(text, colour) {
    const address = /https?:\/\/[^\s<>()"]+(?:\([^\s<>()"]*\)[^\s<>()"]*)*/gi
    let html = "", from = 0, m
    while ((m = address.exec(text)) !== null) {
        const url = m[0].replace(/[.,!?;:']+$/, "")
        html += escape(text.slice(from, m.index)) + "<a href=\"" + escape(url) + "\" style=\"color:" + colour + "\">" + escape(url) + "</a>"
        from = m.index + url.length
    }
    return "<span style=\"white-space:pre-wrap\">" + html + escape(text.slice(from)) + "</span>"
}

function hasLink(text) { return /https?:\/\//i.test(text) }

// The replies under a message, at any depth, with the message itself first.
function thread(messages, root) {
    const inside = new Set([root])
    let grew = true
    while (grew) {
        grew = false
        for (const m of messages) {
            if (!inside.has(m.id) && m.reply_to && inside.has(m.reply_to)) {
                inside.add(m.id)
                grew = true
            }
        }
    }
    return messages.filter(m => inside.has(m.id))
}

// The message a reply's thread starts from, as far back as is held here.
function rootOf(messages, id) {
    const byId = new Map(messages.map(m => [m.id, m]))
    const seen = new Set()
    while (!seen.has(id) && byId.get(id)?.reply_to && byId.has(byId.get(id).reply_to)) {
        seen.add(id)
        id = byId.get(id).reply_to
    }
    return id
}
