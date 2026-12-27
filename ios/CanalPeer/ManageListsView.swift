import SwiftUI

/// A core error code in words, with the HTTP status when there is one (Android's errText).
func errLine(_ code: String) -> String {
    if code == "http_404" { return t("lists_err_404") }
    if code.hasPrefix("http_") { return t("lists_err_http", String(code.dropFirst(5))) }
    return switch code {
    case "unreachable": t("lists_err_unreachable")
    case "too_big": t("lists_err_too_big")
    case "not_text": t("lists_err_not_text")
    case "not_a_list": t("lists_err_not_a_list")
    case "loopback": t("lists_err_loopback")
    case "bad_url": t("lists_err_bad_url")
    case "too_many": t("lists_too_many")
    case "exists": t("lists_exists")
    default: t("lists_err_other")
    }
}

/// Gestionar listas: a card per list (Actualizar · Editar · Borrar), then Añadir lista and Actualizar todas.
struct ManageListsView: View {
    @ObservedObject var model: GuideModel
    var prefill = "" // a list link typed in Abrir enlace: the add sheet opens with it
    @State private var busy = Set<String>() // ids downloading now
    @State private var editing: Editing?
    @State private var deleting: ListInfo?
    @State private var failure: String?

    /// The add (list nil) or edit sheet.
    struct Editing: Identifiable {
        let list: ListInfo?
        var prefill = ""
        var id: String { list?.id ?? "" }
    }

    var body: some View {
        ZStack {
            Color.bg.ignoresSafeArea()
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    // The core's cap counts linked lists too.
                    Text(t("lists_count", model.lists.reduce(0) { $0 + $1.slots }))
                        .font(.outfit(.title2, .semibold)).foregroundStyle(Color.ink)
                    if let failure {
                        Text(errLine(failure)).font(.outfit(.footnote)).foregroundStyle(Color.err)
                    }
                    ForEach(model.lists) { card($0) }
                    Button(t("lists_add")) { editing = Editing(list: nil) }.buttonStyle(AccentButton())
                    if !model.lists.isEmpty {
                        Button(t("lists_refresh_all"), action: refreshAll).buttonStyle(QuietButton())
                    }
                }
                .padding(24)
                .frame(maxWidth: 640)
                .frame(maxWidth: .infinity)
            }
        }
        .sheet(item: $editing) { e in ListForm(model: model, original: e.list, prefill: e.prefill) }
        .onAppear { if !prefill.isEmpty { editing = Editing(list: nil, prefill: prefill) } }
        .confirmationDialog(t("lists_delete_title", deleting?.label ?? ""),
                            isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }),
                            titleVisibility: .visible, presenting: deleting) { l in
            Button(t("lists_delete"), role: .destructive) {
                Task { failure = await model.remove(l.id) }
            }
            Button(t("lists_cancel"), role: .cancel) {}
        } message: { l in
            if l.channels > 0 { Text(t("lists_delete_body", l.channels)) }
        }
    }

    private func card(_ l: ListInfo) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(l.label).font(.outfit(.headline, .semibold)).foregroundStyle(Color.ink).lineLimit(1)
            Text(t("lists_channels", l.channels, l.groups)).font(.outfit(.subheadline)).foregroundStyle(Color.muted)
            Text(busy.contains(l.id) ? "…" : status(l)).font(.outfit(.subheadline))
                .foregroundStyle(l.status == "fine" || busy.contains(l.id) ? Color.accent : Color.err)
            ForEach(details(l), id: \.self) {
                Text($0).font(.outfit(.footnote)).foregroundStyle(Color.muted)
            }
            HStack(spacing: 8) {
                Button(t("lists_refresh")) { refresh([l.id]) }
                Button(t("lists_edit")) { editing = Editing(list: l) }
                Button { deleting = l } label: { Text(t("lists_delete")).foregroundStyle(Color.err) }
            }
            .buttonStyle(QuietButton())
            .padding(.top, 8)
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.panel, in: RoundedRectangle(cornerRadius: 8))
        .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color.line, lineWidth: 1))
    }

    private func status(_ l: ListInfo) -> String {
        switch l.status {
        case "fine": t("lists_ok", agoText(l.fetchedAt))
        case "down": t("lists_down", Date(timeIntervalSince1970: TimeInterval(l.failedSince))
            .formatted(date: .abbreviated, time: .shortened), errLine(l.err))
        default: t("lists_never", errLine(l.err))
        }
    }

    private func details(_ l: ListInfo) -> [String] {
        var d: [String] = []
        if l.label != l.shown { d.append(l.shown) } // a list without a name is already labelled by it
        if l.unsupported > 0 { d.append(t("lists_unsupported", l.unsupported)) }
        for b in l.broken { d.append(t("lists_nested_failed", b.shown, errLine(b.err))) }
        return d
    }

    // One after the other: each card updates as its list comes.
    private func refresh(_ ids: [String]) {
        let ids = ids.filter { !busy.contains($0) }
        busy.formUnion(ids)
        Task {
            for id in ids {
                await model.refresh(id)
                busy.remove(id)
            }
        }
    }

    private func refreshAll() { refresh(model.lists.map(\.id)) }
}

/// Add or edit a list: name and link. The full link appears only in this field.
private struct ListForm: View {
    @ObservedObject var model: GuideModel
    let original: ListInfo?
    let prefill: String
    @State private var name = ""
    @State private var url = ""
    @State private var error: String?
    @State private var saving = false
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        ZStack(alignment: .topLeading) {
            Color.bg.ignoresSafeArea()
            VStack(alignment: .leading, spacing: 12) {
                Text(t(original == nil ? "lists_add" : "lists_edit_title"))
                    .font(.outfit(.title2, .semibold)).foregroundStyle(Color.ink).padding(.bottom, 8)
                field(t("lists_name_hint"), $name)
                field(t("lists_url_hint"), $url).keyboardType(.URL)
                if let error {
                    Text(errLine(error)).font(.outfit(.footnote)).foregroundStyle(Color.err)
                }
                Button(t(saving ? "lists_saving" : "lists_save"), action: save).buttonStyle(AccentButton()).disabled(saving)
                    .opacity(saving ? 0.6 : 1)
                Button(t("lists_cancel")) { dismiss() }.buttonStyle(QuietButton())
            }
            .padding(24)
        }
        .onAppear {
            name = original?.name ?? ""
            url = original?.url ?? prefill
        }
        .presentationDetents([.medium, .large])
    }

    private func field(_ hint: String, _ text: Binding<String>) -> some View {
        TextField("", text: text, prompt: Text(hint).foregroundColor(.muted))
            .font(.outfit(.body)).foregroundStyle(Color.text).tint(.accent)
            .autocorrectionDisabled().textInputAutocapitalization(.never)
            .padding(.horizontal, 14).frame(minHeight: 48)
            .background(Color.panel, in: RoundedRectangle(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color.line, lineWidth: 1))
    }

    private func save() {
        saving = true
        error = nil
        let n = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let u = url.trimmingCharacters(in: .whitespacesAndNewlines)
        Task {
            error = await model.save(original, name: n, url: u)
            saving = false
            if error == nil { dismiss() }
        }
    }
}

/// A secondary button: outlined, the text's color.
struct QuietButton: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.outfit(.subheadline, .semibold))
            .foregroundStyle(Color.text)
            .padding(.horizontal, 14)
            .frame(minHeight: 40)
            .frame(maxWidth: .infinity)
            .background(Color.panel.opacity(configuration.isPressed ? 0.6 : 1), in: RoundedRectangle(cornerRadius: 8))
            .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color.line, lineWidth: 1))
    }
}
