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
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    Text("Sign in with a grokwork login token. Mint it on the web at Account → Tokens after you sign in there.")
                        .foregroundStyle(.secondary)
                    OpaqueCard {
                        VStack(alignment: .leading, spacing: 12) {
                            Text("Public HTTPS URL")
                                .font(.subheadline.weight(.semibold))
                            TextField("https://grok.example.com", text: $host)
                                .textInputAutocapitalization(.never)
                                .keyboardType(.URL)
                                .autocorrectionDisabled()
                            Text("Login token")
                                .font(.subheadline.weight(.semibold))
                            SecureField("gl_…", text: $token)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                        }
                    }
                    if let error {
                        Text(error).foregroundStyle(.red)
                    }
                    GlassChrome {
                        PrimaryButton(title: model.signingIn ? "Signing in…" : "Sign in") {
                            Task { await signIn() }
                        }
                        .disabled(model.signingIn)
                        .accessibilityLabel("Sign in")
                        Button("Scan QR") { scanning = true }
                            .buttonStyle(.glass)
                            .accessibilityLabel("Scan login token QR code")
                    }
                }
                .padding()
            }
            .background(Theme.canvas)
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
