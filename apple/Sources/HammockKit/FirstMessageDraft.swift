/// Start an Agent's first message as you've typed it, and any whose agent
/// couldn't start while you were typing another: each is offered in turn,
/// so none is lost.
struct FirstMessageDraft: Equatable {
    var text = ""
    private var unsent: [String] = []

    /// Its message has gone (to an agent, or a task of its own): the next that couldn't, if any.
    mutating func sent() {
        text = ""
        offerNext()
    }

    /// An agent couldn't start with message: to try again with, now or after what's typed.
    mutating func failed(_ message: String) {
        guard !message.isEmpty, message != text else { return }
        if text.isEmpty { text = message } else { unsent.append(message) }
    }

    /// message is what's being typed now; what was waits its turn.
    mutating func put(_ message: String) {
        if !text.isEmpty, text != message { unsent.insert(text, at: 0) }
        text = message
        offerNext()
    }

    /// With nothing typed, one that couldn't be sent.
    mutating func offerNext() {
        if text.isEmpty, !unsent.isEmpty { text = unsent.removeFirst() }
    }
}
