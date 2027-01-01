package ch.chaxiraxi.networkmapper;

import org.json.JSONException;
import org.json.JSONObject;

import java.io.File;
import java.io.IOException;
import java.util.concurrent.TimeUnit;

import okhttp3.HttpUrl;
import okhttp3.Call;
import okhttp3.MediaType;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.RequestBody;
import okhttp3.Response;
import okio.BufferedSource;

final class AccountApi {
    private static final MediaType JSON = MediaType.get("application/json");
    private static final MediaType ZIP = MediaType.get("application/zip");
    private final OkHttpClient client;

    AccountApi() {
        this(new OkHttpClient.Builder().connectTimeout(15, TimeUnit.SECONDS)
                .readTimeout(45, TimeUnit.SECONDS).writeTimeout(45, TimeUnit.SECONDS)
                .callTimeout(15, TimeUnit.MINUTES).retryOnConnectionFailure(false)
                .followRedirects(false).followSslRedirects(false).build());
    }

    AccountApi(OkHttpClient client) {
        this.client = client;
    }

    static String baseAddress(String value) {
        String address = value.trim().replaceAll("/+$", "");
        HttpUrl parsed = HttpUrl.parse(address);
        if (parsed == null || !parsed.isHttps() || !parsed.username().isEmpty() || !parsed.password().isEmpty()
                || parsed.query() != null || parsed.fragment() != null) {
            throw new IllegalArgumentException("Saisis une adresse HTTPS sans identifiants, paramètres ou fragment.");
        }
        return parsed.toString().replaceAll("/+$", "");
    }

    Login login(String address, String username, String password) throws IOException {
        if (username.isBlank() || password.isEmpty()) throw new IllegalArgumentException("Saisis ton identifiant et ton mot de passe.");
        try {
            JSONObject payload = new JSONObject().put("username", username.trim()).put("password", password);
            Request request = request(address, "auth/login").post(RequestBody.create(payload.toString(), JSON)).build();
            try (Response response = client.newCall(request).execute()) {
                requireSuccess(response, 200);
                JSONObject reply = readJson(response);
                return new Login(identity(reply), bearer(reply.getString("token")));
            }
        } catch (JSONException | IllegalArgumentException invalid) {
            throw invalidReply();
        }
    }

    Login personalToken(String address, String token) throws IOException {
        String credential = bearer(token.trim());
        Request request = request(address, "auth/me").header("Authorization", "Bearer " + credential).build();
        try (Response response = client.newCall(request).execute()) {
            requireSuccess(response, 200);
            return new Login(identity(readJson(response)), credential);
        }
    }

    void logout(Settings.Credentials credentials) throws IOException {
        Request request = authorized(credentials, "auth/logout")
                .post(RequestBody.create(new byte[0], null)).build();
        try (Response response = client.newCall(request).execute()) {
            requireSuccess(response, 204);
        }
    }

    DeviceResolution resolveDevice(Settings.Credentials credentials, String installation) throws IOException {
        return resolveDevice(credentials, installation, null);
    }

    DeviceResolution resolveDevice(Settings.Credentials credentials, String installation, RestoreCancellation cancellation) throws IOException {
        Request request = authorized(credentials, "devices/resolve").header("X-Device-Id", installation).build();
        Call call = client.newCall(request);
        if (cancellation != null) cancellation.attach(call);
        try (Response response = call.execute()) {
            requireSuccess(response, 200);
            return DeviceResolution.parse(readJson(response, 512 * 1024));
        } finally {
            if (cancellation != null) cancellation.detach(call);
        }
    }

    DeviceResolution linkDevice(Settings.Credentials credentials, String installation, String chosenId,
                                JSONObject profile) throws IOException {
        try {
            JSONObject payload = new JSONObject().put("deviceId", chosenId == null ? JSONObject.NULL : chosenId)
                    .put("profile", profile);
            Request request = authorized(credentials, "devices/resolve").header("X-Device-Id", installation)
                    .put(RequestBody.create(payload.toString(), JSON)).build();
            try (Response response = client.newCall(request).execute()) {
                requireSuccess(response, 200);
                DeviceResolution result = DeviceResolution.parse(readJson(response, 512 * 1024));
                if (!java.util.Objects.equals(chosenId == null ? installation : chosenId, result.id)) throw new BadReply();
                return result;
            }
        } catch (JSONException invalid) {
            throw new BadReply();
        }
    }

    enum UploadResult { CREATED, ALREADY_EXISTS, CONFLICT }

    UploadResult upload(Settings.Credentials credentials, String deviceId, String uuid, File archive) throws IOException {
        return send(credentials, deviceId, uuid, archive, false).result;
    }

    SyncAck syncUpload(Settings.Credentials credentials, String deviceId, String uuid, File archive) throws IOException {
        return send(credentials, deviceId, uuid, archive, true);
    }

    private SyncAck send(Settings.Credentials credentials, String deviceId, String uuid, File archive,
                         boolean sync) throws IOException {
        Request request = authorized(credentials, "trips").header("X-Device-Id", deviceId)
                .post(RequestBody.create(archive, ZIP)).build();
        try (Response response = client.newCall(request).execute()) {
            UploadResult result;
            String status;
            switch (response.code()) {
                case 201: result = UploadResult.CREATED; status = "created"; break;
                case 200: result = UploadResult.ALREADY_EXISTS; status = "already_exists"; break;
                case 409: result = UploadResult.CONFLICT; status = "conflict"; break;
                case 410:
                    if (!sync) throw new Rejected(response.code());
                    result = null; status = "deleted"; break;
                default: throw new Rejected(response.code());
            }
            JSONObject reply = readJson(response);
            if (!uuid.equals(reply.optString("uuid")) || !status.equals(reply.optString("status"))) throw invalidReply();
            SyncProof proof = readProof(reply);
            if (result == null && proof == null) throw invalidReply();
            return new SyncAck(result, proof);
        }
    }

    JSONObject syncPage(Settings.Credentials credentials, String device, long cursor) throws IOException {
        return syncPage(credentials, device, cursor, null);
    }

    JSONObject syncPage(Settings.Credentials credentials, String device, long cursor, RestoreCancellation cancellation) throws IOException {
        Request.Builder request = authorized(credentials, "sync?since=" + cursor).header("X-Device-Id", device);
        Call call = client.newCall(request.build());
        if (cancellation != null) cancellation.attach(call);
        try (Response response = call.execute()) {
            requireSuccess(response, 200);
            return readJson(response, 256 * 1024);
        } finally {
            if (cancellation != null) cancellation.detach(call);
        }
    }

    SessionArchiveReader.Result download(Settings.Credentials credentials, String device, String uuid,
                                          SyncProof proof, File cacheDirectory) throws IOException {
        return download(credentials, device, uuid, proof, cacheDirectory, null);
    }

    SessionArchiveReader.Result download(Settings.Credentials credentials, String device, String uuid,
                                          SyncProof proof, File cacheDirectory, RestoreCancellation cancellation) throws IOException {
        Request request = authorized(credentials, "trips/" + SessionArchiveWriter.canonicalUuid(uuid) + "/archive")
                .header("X-Device-Id", device).build();
        Call call = client.newCall(request);
        if (cancellation != null) cancellation.attach(call);
        try (Response response = call.execute()) {
            requireSuccess(response, 200);
            if (response.body() == null || !Long.toString(proof.revision).equals(response.header("X-Trip-Revision"))
                    || !proof.digest.equals(response.header("X-Trip-Digest"))) throw invalidReply();
            return SessionArchiveReader.read(response.body().byteStream(), cacheDirectory);
        } finally {
            if (cancellation != null) cancellation.detach(call);
        }
    }

    static SyncProof readProof(JSONObject reply) throws IOException {
        if (!reply.has("revision") && !reply.has("digest")) return null;
        long revision = reply.optLong("revision", -1);
        String digest = reply.optString("digest");
        if (revision <= 0 || !digest.matches("[0-9a-f]{64}")) throw invalidReply();
        return new SyncProof(revision, digest);
    }

    static final class SyncAck {
        final UploadResult result;
        final SyncProof proof;
        SyncAck(UploadResult result, SyncProof proof) {
            this.result = result;
            this.proof = proof;
        }
    }

    static final class SyncProof {
        final long revision;
        final String digest;
        SyncProof(long revision, String digest) {
            this.revision = revision;
            this.digest = digest;
        }
    }

    private static Request.Builder request(String address, String route) {
        return new Request.Builder().url(baseAddress(address) + "/api/v1/" + route)
                .header("Accept", "application/json").header("Cache-Control", "no-store");
    }

    private static Request.Builder authorized(Settings.Credentials credentials, String route) {
        return request(credentials.baseUrl, route).header("Authorization", "Bearer " + bearer(credentials.token));
    }

    private static String bearer(String value) {
        if (value.isEmpty() || value.length() > 4096 || value.chars().anyMatch(c -> c < 33 || c > 126)) {
            throw new IllegalArgumentException("Le jeton saisi est invalide.");
        }
        return value;
    }

    private static void requireSuccess(Response response, int status) throws Rejected {
        if (response.code() != status) throw new Rejected(response.code());
    }

    private static JSONObject readJson(Response response) throws IOException {
        return readJson(response, 16384);
    }

    private static JSONObject readJson(Response response, long limit) throws IOException {
        if (response.body() == null) throw invalidReply();
        BufferedSource source = response.body().source();
        if (source.request(limit + 1)) throw invalidReply();
        try {
            return new JSONObject(source.readUtf8());
        } catch (JSONException error) {
            throw invalidReply();
        }
    }

    private static Identity identity(JSONObject body) throws IOException {
        try {
            String id = SessionArchiveWriter.canonicalUuid(body.getString("accountId"));
            String username = body.getString("username");
            if (username.isBlank() || username.length() > 256) throw invalidReply();
            return new Identity(id, username);
        } catch (JSONException | IllegalArgumentException error) {
            throw invalidReply();
        }
    }

    private static IOException invalidReply() {
        return new BadReply();
    }

    static final class BadReply extends IOException {
        BadReply() { super("Le serveur a renvoyé une réponse inattendue."); }
    }

    static final class Rejected extends IOException {
        final int status;
        Rejected(int status) {
            super("HTTP " + status);
            this.status = status;
        }
    }

    static final class Identity {
        final String id;
        final String username;

        Identity(String id, String username) {
            this.id = id;
            this.username = username;
        }
    }

    static final class Login {
        final Identity identity;
        final String token;

        Login(Identity identity, String token) {
            this.identity = identity;
            this.token = token;
        }
    }
}
