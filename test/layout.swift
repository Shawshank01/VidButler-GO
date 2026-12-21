// Run on macOS after building the frontend: swift test/layout.swift
import Cocoa
import WebKit

final class PreviewCheck: NSObject, WKNavigationDelegate {
    func webView(_ view: WKWebView, didFinish navigation: WKNavigation!) {
        view.evaluateJavaScript("""
        (() => {
            const panel = document.getElementById('aiPanel');
            const visible = () => panel.getClientRects().length > 0;
            if (document.body.dataset.mode !== 'ai' || !visible()) return 'AI panel did not open';
            document.getElementById('modeClassicBtn').click();
            if (visible() || !document.getElementById('url').getClientRects().length) return 'Classic switch failed';
            document.getElementById('modeAiBtn').click();
            if (!visible()) return 'AI switch failed';
            if (!document.getElementById('runCommandBtn').disabled) return 'Native action enabled';
            window.showUpdateModal({ notes: "## What's New\\n\\n### Playlist downloads\\n- Choose **videos**\\n- [Details](https://example.com) <img>" });
            const notes = document.getElementById('updateModalNotes');
            if (!notes.getClientRects().length || !notes.querySelector('h4') || !notes.querySelector('h5')
                || notes.querySelectorAll('ul > li').length !== 2 || !notes.querySelector('strong')
                || !notes.querySelector('a') || notes.querySelector('img')) return 'Release notes Markdown failed';
            return window.previewErrors.join(' / ') || 'ok';
        })()
        """) { result, error in
            print(error?.localizedDescription ?? String(describing: result))
            exit(result as? String == "ok" ? 0 : 1)
        }
    }
}

let app = NSApplication.shared
let config = WKWebViewConfiguration()
config.userContentController.addUserScript(WKUserScript(
    source: "window.previewErrors = []; window.addEventListener('error', e => previewErrors.push(e.message || 'Resource load failed'), true);",
    injectionTime: .atDocumentStart, forMainFrameOnly: true))
let view = WKWebView(frame: CGRect(x: 0, y: 0, width: 1080, height: 800), configuration: config)
let check = PreviewCheck()
view.navigationDelegate = check
let dir = URL(fileURLWithPath: FileManager.default.currentDirectoryPath).appendingPathComponent("frontend/dist")
view.loadFileURL(dir.appendingPathComponent("index.html"), allowingReadAccessTo: dir)
DispatchQueue.main.asyncAfter(deadline: .now() + 30) { print("WebView timed out"); exit(1) }
app.run()
