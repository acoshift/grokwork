import SwiftUI
import VisionKit

struct LoginView: View {
    @Environment(AppModel.self) private var model
    @State private var host = ""
    @State private var token = ""
    @State private var scanning = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Host", text: $host, prompt: Text("https://grok.example.com"))
                        .textInputAutocapitalization(.never)
                        .keyboardType(.URL)
                        .textContentType(.URL)
                        .autocorrectionDisabled()
                        .accessibilityLabel("Public HTTPS URL")
                    SecureField("Login token", text: $token, prompt: Text("Login token (gl_…)"))
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Button { scanning = true } label: { Label("Scan QR code", systemImage: "qrcode.viewfinder") }
                        .accessibilityLabel("Scan login token QR code")
                } footer: {
                    Text("Create a login token on the web at Account → Tokens.")
                }
                if let error {
                    Section { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                }
                Section {
                    PrimaryButton(title: model.signingIn ? "Signing in…" : "Sign in") {
                        Task { await signIn() }
                    }
                    .disabled(model.signingIn || host.isEmpty || token.isEmpty)
                    .accessibilityLabel("Sign in")
                }
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            }
            .frame(maxWidth: 560)
            .frame(maxWidth: .infinity)
            .background(Color(.systemGroupedBackground))
            .navigationTitle("Grok Work")
            .sheet(isPresented: $scanning) {
                NavigationStack {
                    Group {
                        if DataScannerViewController.isSupported {
                            QRScannerView { code in
                                if let parsed = LoginToken.normalize(code) {
                                    token = parsed
                                    scanning = false
                                }
                            }
                        } else {
                            Text("QR scanning is not available on this device.")
                                .padding()
                        }
                    }
                    .navigationTitle("Scan token")
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("Close") { scanning = false }
                        }
                    }
                }
            }
        }
    }

    private func signIn() async {
        error = nil
        do {
            try await model.signIn(host: host, token: token)
            token = ""
            scanning = false
        } catch {
            self.error = error.localizedDescription
        }
    }
}
