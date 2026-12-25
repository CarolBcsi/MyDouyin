package com.github.catvod;

/** Where the host's loopback server listens. Newer plugins look this class up by name. */
public final class Proxy {
    private static volatile int port = -1;

    public static void set(int value) { port = value; }
    public static int getPort() { return port; }
    /** The server is loopback-only, so there is no LAN address to give when local is false. */
    public static String getUrl(boolean local) { return "http://127.0.0.1:" + port + "/proxy"; }
}
