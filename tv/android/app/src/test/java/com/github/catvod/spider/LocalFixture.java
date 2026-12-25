package com.github.catvod.spider;

import android.content.Context;
import com.github.catvod.crawler.Spider;
import java.io.ByteArrayInputStream;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/** Also compiled with D8 for the Android TV smoke test. */
public class LocalFixture extends Spider {
    private int count;
    @Override public void init(Context context, String ext) throws Exception {
        if (ext.equals("native")) throw new UnsatisfiedLinkError();
        if (ext.equals("signature")) throw new SecurityException();
        if (ext.equals("missing")) throw new NoClassDefFoundError();
        super.init(context, ext);
    }
    @Override public String homeContent(boolean filter) {
        return result(extend + "-" + (++count));
    }
    @Override public String categoryContent(String tid, String pg, boolean filter, HashMap<String, String> extend) {
        return result(tid + pg + extend.get("year"));
    }
    @Override public String searchContent(String key, boolean quick) throws Exception {
        if (key.equals("throw")) throw new LinkageError();
        if (key.equals("wait")) Thread.sleep(30000);
        return result(key);
    }
    @Override public String detailContent(List<String> ids) { return result(ids.get(0)); }
    @Override public String playerContent(String flag, String id, List<String> flags) {
        if (extend.equals("proxy")) return "{\"url\":\"proxy:\\/\\/do=play&id=" + id + "\"}";
        if (extend.equals("getUrl")) return "{\"url\":[\"HD\",\"" + Proxy.getUrl() + "?do=play&id=" + id + "\"]}";
        return "{\"url\":\"https://example.org/" + id + ".mp4\",\"parse\":0}";
    }
    @Override public Object[] proxyLocal(Map<String, String> params) {
        String body = extend + ":" + params.get("do") + ":" + params.get("id") + ":" + params.get("range");
        Map<String, String> headers = new HashMap<>();
        headers.put("Accept-Ranges", "bytes");
        return new Object[]{206, "video/mp4", new ByteArrayInputStream(body.getBytes()), headers};
    }
    private String result(String title) {
        return "{\"list\":[{\"vod_id\":\"42\",\"vod_name\":\"" + title + "\",\"vod_play_from\":\"DEX\",\"vod_play_url\":\"Play$42\"}]}";
    }
}
