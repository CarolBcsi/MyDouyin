package com.github.catvod.crawler;

import android.content.Context;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import okhttp3.Dns;
import okhttp3.OkHttpClient;

/** Parent-loader ABI shared with CatVod DEX plugins. */
public abstract class Spider {
    protected Context context;
    protected String extend;
    public String siteKey;

    public static Dns safeDns() { return Dns.SYSTEM; }
    public static OkHttpClient client() { return Http.CLIENT; }
    private static final class Http { static final OkHttpClient CLIENT = new OkHttpClient(); }

    public void init(Context context) throws Exception { this.context = context; }
    public void init(Context context, String extend) throws Exception {
        this.extend = extend;
        init(context);
    }
    public String homeContent(boolean filter) throws Exception { return "{}"; }
    public String homeVideoContent() throws Exception { return "{}"; }
    public String categoryContent(String tid, String pg, boolean filter, HashMap<String, String> extend) throws Exception {
        return categoryContent(tid, pg, filter, (Map<String, String>) extend);
    }
    public String categoryContent(String tid, String pg, boolean filter, Map<String, String> extend) throws Exception { return "{}"; }
    public String detailContent(List<String> ids) throws Exception { return "{}"; }
    public String searchContent(String key, boolean quick) throws Exception { return "{}"; }
    public String searchContent(String key, boolean quick, String pg) throws Exception {
        return searchContent(key, quick);
    }
    public String playerContent(String flag, String id, List<String> vipFlags) throws Exception { return "{}"; }
    public String action(String action) throws Exception { return ""; }
    /** What the host calls for /proxy. Older plugins override proxyLocal, newer ones this. */
    public Object[] proxy(Map<String, String> params) throws Exception { return proxyLocal(params); }
    public Object[] proxyLocal(Map<String, String> params) throws Exception { return null; }
    public boolean manualVideoCheck() { return false; }
    public boolean isVideoFormat(String url) { return false; }
    public void destroy() { }
}
