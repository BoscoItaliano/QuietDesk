#if os(iOS)
import QuietDeskCore
import SwiftUI

struct MobileOutboundProxySettings: View {
    typealias Scope = OutboundProxyRouting.Scope

    @Environment(\.dismiss) private var dismiss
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
        NavigationStack {
            Form {
                Picker("范围", selection: $scope) {
                    Text("账号控制面").tag(Scope.account)
                    Text("应用中继").tag(Scope.relay)
                    Text("设备直连").tag(Scope.direct)
                }
                Toggle("此范围必经代理", isOn: $enabled)
                if enabled {
                    Picker("协议", selection: $kind) {
                        ForEach(OutboundProxy.Kind.allCases, id: \.self) { Text($0.title).tag($0) }
                    }
                    TextField("代理域名或 IP（IPv6 不加括号）", text: $host).textInputAutocapitalization(.never).autocorrectionDisabled()
                    TextField("端口", text: $port).keyboardType(.numberPad)
                    Toggle("使用代理账号认证", isOn: $authentication)
                    if authentication {
                        SecureField("用户名", text: $username)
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
                Text("启用后，目标域名由代理解析。")
                    .font(.caption)
            }
            .navigationTitle("出站代理")
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } } }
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
#endif
