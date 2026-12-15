package org.dialogo;

import android.app.Activity;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.webkit.WebChromeClient;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Toast;
import org.json.JSONObject;

/** El panel de FreeLLMAPI, con la sesión ya abierta. */
public class Panel extends Activity {
    private WebView web;

    @Override protected void onCreate(Bundle b) {
        super.onCreate(b);
        final String url = getIntent().getStringExtra("url"), ficha = getIntent().getStringExtra("ficha");
        if (url == null || ficha == null || !url.startsWith("http://127.0.0.1:")) { finish(); return; }
        web = new WebView(this);
        web.setBackgroundColor(getResources().getColor(R.color.fondo));
        web.getSettings().setJavaScriptEnabled(true);
        web.getSettings().setDomStorageEnabled(true);
        web.getSettings().setAllowFileAccess(false);
        web.getSettings().setAllowContentAccess(false);
        web.setWebChromeClient(new WebChromeClient());
        web.setWebViewClient(new WebViewClient() {
            private boolean dentro;
            @Override public void onPageFinished(WebView v, String u) {
                if (dentro || !u.startsWith(url + "/")) return;
                dentro = true; // primero se guarda la sesión en su origen; después se abre la página de claves
                v.evaluateJavascript("localStorage.setItem('freellmapi_dashboard_token'," + JSONObject.quote(ficha) + ");location.replace('/keys')", null);
            }
            @Override public boolean shouldOverrideUrlLoading(WebView v, String u) {
                if (u.startsWith(url + "/")) return false;
                if (u.startsWith("https://")) { // páginas de los proveedores: al navegador
                    try { startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(u))); }
                    catch (Exception e) { Toast.makeText(Panel.this, "No hay navegador para abrir " + u, Toast.LENGTH_LONG).show(); }
                }
                return true;
            }
        });
        setContentView(web);
        web.loadUrl(url + "/api/ping");
    }

    @Override public void onBackPressed() {
        if (web != null && web.canGoBack()) web.goBack(); else finish();
    }
    @Override protected void onDestroy() { if (web != null) web.destroy(); super.onDestroy(); }
}
