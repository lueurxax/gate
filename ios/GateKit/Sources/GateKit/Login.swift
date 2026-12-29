import Foundation
import Security

/// Lets this phone act for its owner.
public struct Login: Codable, Equatable, Sendable {
    public let server: URL, token: String, name: String

    public init(server: URL, token: String, name: String) {
        (self.server, self.token, self.name) = (server, token, name)
    }
}

public protocol LoginStore: Sendable {
    func load() throws -> Login?
    func save(_ login: Login) throws
}

/// Keeps the login in the Keychain group that the app shares with its
/// notification extension: the first group in the entitlements of both.
///
/// The login can be read while the phone is locked, so that a notification can
/// show its summary, but not before the first unlock after a restart. No other
/// phone can use it: in a backup it is encrypted with a key that never leaves
/// this phone.
public struct KeychainStore: LoginStore {
    private var item: [CFString: Any] {
        [kSecClass: kSecClassGenericPassword, kSecAttrService: "xax.Gate", kSecAttrAccount: "login"]
    }

    public init() {}

    public func load() throws -> Login? {
        var found: CFTypeRef?
        let status = SecItemCopyMatching(item.merging([kSecReturnData: true]) { $1 } as CFDictionary, &found)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = found as? Data else { throw KeychainError(status: status) }
        return try JSONDecoder().decode(Login.self, from: data)
    }

    public func save(_ login: Login) throws {
        let value: [CFString: Any] = [
            kSecValueData: try JSONEncoder().encode(login),
            kSecAttrAccessible: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
        ]
        var status = SecItemUpdate(item as CFDictionary, value as CFDictionary)
        if status == errSecItemNotFound {
            status = SecItemAdd(item.merging(value) { $1 } as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw KeychainError(status: status) }
    }
}

public struct KeychainError: Error { public let status: OSStatus }
