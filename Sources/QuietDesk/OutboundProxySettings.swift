import QuietDeskCore
import Security
import SwiftUI

enum OutboundProxySettings {
    typealias Scope = OutboundProxyRouting.Scope

    struct Profile: Codable {
        let kind: OutboundProxy.Kind
        let host: String
        let port: UInt16
        let credential: String?
    }

    private struct Credential: Codable {
        let username: String
        let password: String
    }

    private static func preference(_ scope: Scope) -> String { "outboundProxy." + scope.rawValue }

    static func profile(_ scope: Scope) throws -> Profile? {
        guard let data = UserDefaults.standard.object(forKey: preference(scope)) else { return nil }
        guard let data = data as? Data, let profile = try? JSONDecoder().decode(Profile.self, from: data) else {
            throw OutboundProxy.Failure.configuration
        }
        return profile
    }

    private static func query(_ reference: String) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: (Bundle.main.bundleIdentifier ?? "QuietDesk") + ".outboundProxy",
         kSecAttrAccount as String: reference]
    }

    private static func load(_ scope: Scope) throws -> OutboundProxy? {
        guard let profile = try profile(scope) else { return nil }
        var credential = Credential(username: "", password: "")
        if let reference = profile.credential {
            var lookup = query(reference)
            lookup[kSecReturnData as String] = true
            lookup[kSecMatchLimit as String] = kSecMatchLimitOne
            var result: CFTypeRef?
            guard SecItemCopyMatching(lookup as CFDictionary, &result) == errSecSuccess,
                  let data = result as? Data,
                  let stored = try? JSONDecoder().decode(Credential.self, from: data) else {
                throw OutboundProxy.Failure.configuration
            }
            credential = stored
        }
        return try OutboundProxy(kind: profile.kind, host: profile.host, port: profile.port,
                                 username: credential.username, password: credential.password)
    }

    static func install() {
        let profiles = Dictionary(uniqueKeysWithValues: Scope.allCases.map { scope in
            (scope, Result { try load(scope) })
        })
        OutboundProxyRouting.configure { scope in try profiles[scope]?.get() }
    }

    static func save(_ scope: Scope, proxy: OutboundProxy?) throws {
        let previous = (try? profile(scope))?.credential
        if let proxy {
            let reference = proxy.username.isEmpty ? nil : UUID().uuidString
            let updated = Profile(kind: proxy.kind, host: proxy.host, port: proxy.port, credential: reference)
            let data = try JSONEncoder().encode(updated)
            if let reference {
                var attributes = query(reference)
                attributes[kSecValueData as String] = try JSONEncoder().encode(Credential(username: proxy.username, password: proxy.password))
                guard SecItemAdd(attributes as CFDictionary, nil) == errSecSuccess else {
                    throw OutboundProxy.Failure.configuration
                }
            }
            UserDefaults.standard.set(data, forKey: preference(scope))
        } else {
            UserDefaults.standard.removeObject(forKey: preference(scope))
        }
        if let previous { SecItemDelete(query(previous) as CFDictionary) }
    }
}

struct OutboundProxySettingsView: View {
    typealias Scope = OutboundProxyRouting.Scope

    @State private var scope: Scope = .account
    @State private var enabled = false
    @State private var kind: OutboundProxy.Kind = .connect
    @State private var host = ""
    @State private var port = ""
    @State private var authentication = false
    @State private var username = ""
    @State private var password = ""
    @State private var status = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            DeskSettingsPageHeading(title: "出站代理",
                detail: "三个范围独立设置。启用时该范围必经代理，目标域名由代理解析。")
            Picker("范围", selection: $scope) {
                Text("账号控制面").tag(Scope.account)
                Text("应用中继").tag(Scope.relay)
                Text("设备直连").tag(Scope.direct)
            }
            .pickerStyle(.segmented)
            Toggle("此范围必经代理", isOn: $enabled)
            if enabled {
                Picker("协议", selection: $kind) {
                    ForEach(OutboundProxy.Kind.allCases, id: \.self) { Text($0.title).tag($0) }
                }
                TextField("代理域名或 IP（IPv6 不加括号）", text: $host)
                TextField("端口", text: $port)
                Toggle("使用代理账号认证", isOn: $authentication)
                if authentication {
                    TextField("用户名", text: $username)
                    SecureField("密码", text: $password)
                    Text("修改并保存时请重新输入代理用户名和密码。").font(.caption)
                }
                Text("代理凭据由钥匙串保存。HTTP CONNECT 和 SOCKS5 的代理认证经过代理所在网络，请使用可信的代理和网络。")
                    .font(.caption)
            } else {
                Text("使用原有线路及 DNS 行为。").font(.caption)
            }
            Button("保存代理设置", action: save)
            if !status.isEmpty { Text(status).font(.caption).textSelection(.enabled) }
        }
        .onAppear(perform: load)
        .onChange(of: scope) { _, _ in load() }
    }

    private func load() {
        status = ""
        username = ""
        password = ""
        let profile = try? OutboundProxySettings.profile(scope)
        enabled = profile != nil
        kind = profile?.kind ?? .connect
        host = profile?.host ?? ""
        port = profile.map { String($0.port) } ?? ""
        authentication = profile?.credential != nil
    }

    private func save() {
        do {
            var proxy: OutboundProxy?
            if enabled {
                guard let number = UInt16(port), !authentication || (!username.isEmpty && !password.isEmpty) else {
                    throw OutboundProxy.Failure.configuration
                }
                proxy = try OutboundProxy(kind: kind, host: host, port: number,
                                          username: authentication ? username : "", password: authentication ? password : "")
            }
            try OutboundProxySettings.save(scope, proxy: proxy)
            password = ""
            username = ""
            status = "已保存。退出并重新打开 QuietDesk 后生效。"
        } catch { status = error.localizedDescription }
    }
}
