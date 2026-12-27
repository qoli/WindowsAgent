// A short-lived helper for a WindowsAgent-owned P-256 key. No network,
// credential lookup, command line secrets or software fallback.
import CryptoKit
import Foundation
import Security

enum Failure: Error { case invalid, unavailable }

func validatedMessage(_ data: Data) throws -> Data {
    guard data.count <= 8192,
          let envelope = try JSONSerialization.jsonObject(with: data) as? [String: Any],
          envelope["domain"] as? String == "codex-device-key-sign-payload/v1",
          let payload = envelope["payload"] as? [String: Any],
          let kind = payload["type"] as? String,
          ["remoteControlClientEnrollment", "remoteControlClientConnection"].contains(kind)
    else { throw Failure.invalid }
    return data
}

func evaluate(_ input: [String: String]) throws -> [String: String] {
    // The offline test never creates a hardware key or a Keychain item.
    if input == ["op": "self-test"] {
        let key = P256.Signing.PrivateKey()
        let sample = Data(#"{"domain":"codex-device-key-sign-payload/v1","payload":{"type":"remoteControlClientConnection"}}"#.utf8)
        let signature = try key.signature(for: validatedMessage(sample))
        let verifier = try P256.Signing.PublicKey(derRepresentation: key.publicKey.derRepresentation)
        guard verifier.isValidSignature(signature, for: sample),
              (try? validatedMessage(Data("{}".utf8))) == nil
        else { throw Failure.invalid }
        return ["self-test": "ok"]
    }
    guard SecureEnclave.isAvailable else { throw Failure.unavailable }
    if input == ["op": "available"] {
        return ["device": "secure-enclave"]
    }
    if input == ["op": "create"] {
        guard let acl = SecAccessControlCreateWithFlags(
            nil, kSecAttrAccessibleWhenUnlockedThisDeviceOnly, .privateKeyUsage, nil
        ) else { throw Failure.unavailable }
        let key = try SecureEnclave.P256.Signing.PrivateKey(accessControl: acl)
        return [
            "wrapped": key.dataRepresentation.base64EncodedString(),
            "public": key.publicKey.derRepresentation.base64EncodedString(),
        ]
    }
    guard input["op"] == "sign",
          let wrapped = Data(base64Encoded: input["wrapped"] ?? ""),
          let data = Data(base64Encoded: input["payload"] ?? "")
    else { throw Failure.invalid }
    let message = try validatedMessage(data)
    let key = try SecureEnclave.P256.Signing.PrivateKey(dataRepresentation: wrapped)
    guard key.publicKey.derRepresentation.base64EncodedString() == input["public"]
    else { throw Failure.invalid }
    let signature = try key.signature(for: message)
    guard key.publicKey.isValidSignature(signature, for: message) else { throw Failure.invalid }
    return ["signature": signature.derRepresentation.base64EncodedString()]
}

do {
    let data = FileHandle.standardInput.readDataToEndOfFile()
    guard data.count <= 32768,
          let request = try JSONSerialization.jsonObject(with: data) as? [String: String]
    else { throw Failure.invalid }
    let output = try evaluate(request)
    FileHandle.standardOutput.write(try JSONSerialization.data(withJSONObject: output))
} catch {
    exit(1)
}
