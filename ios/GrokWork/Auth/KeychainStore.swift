import Foundation
import Security

enum KeychainStore {
    private static let service = "com.acoshift.grokwork"
    private static let hostAccount = "host"
    private static let tokenAccount = "gl_token"
    private static let deviceAccount = "device_id"

    static func deviceID() -> String {
        if let existing = get(account: deviceAccount), !existing.isEmpty {
            return existing
        }
        let id = UUID().uuidString
        try? set(account: deviceAccount, value: id)
        return id
    }

    static func save(host: String, token: String) throws {
        try set(account: hostAccount, value: host)
        try set(account: tokenAccount, value: token)
    }

    static func load() -> (host: String, token: String)? {
        guard let host = get(account: hostAccount), let token = get(account: tokenAccount) else {
            return nil
        }
        return (host, token)
    }

    static func clear() {
        delete(account: hostAccount)
        delete(account: tokenAccount)
    }

    private static func set(account: String, value: String) throws {
        delete(account: account)
        let data = Data(value.utf8)
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
        ]
        let status = SecItemAdd(query as CFDictionary, nil)
        guard status == errSecSuccess else {
            throw APIClientError.transport("keychain write failed")
        }
    }

    private static func get(account: String) -> String? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var item: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &item)
        guard status == errSecSuccess, let data = item as? Data else { return nil }
        return String(data: data, encoding: .utf8)
    }

    private static func delete(account: String) {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
        SecItemDelete(query as CFDictionary)
    }
}
