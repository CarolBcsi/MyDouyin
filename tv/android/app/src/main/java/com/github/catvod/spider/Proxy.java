package com.github.catvod.spider;

import java.util.Map;

/** Fallback for plugins that expect the host to supply Proxy. Most JARs bring their own. */
public class Proxy {
    public static void init() { }
    public static int getPort() { return com.github.catvod.Proxy.getPort(); }
    public static String getUrl() { return getUrl(true); }
    public static String getUrl(boolean local) { return com.github.catvod.Proxy.getUrl(local); }
    public static String getProxyUrl() { return getUrl(true); }
    public static Object[] proxy(Map<String, String> params) throws Exception { return null; }
}
