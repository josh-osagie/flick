import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ActivityIndicator,
  AppState,
  Modal,
  Platform,
  Pressable,
  SafeAreaView,
  ScrollView,
  StatusBar,
  StyleSheet,
  Switch,
  Text,
  TextInput,
  View,
} from "react-native";
import {
  CameraView,
  useCameraPermissions,
  type BarcodeScanningResult,
} from "expo-camera";
import * as Clipboard from "expo-clipboard";
import { useFonts } from "expo-font";
import { QrPairingPayloadSchema, type PairedPeer } from "@flick/protocol";
import {
  clearTransferHistory,
  connectToPairedPeer,
  disconnectPeer,
  getPairedPeer,
  getSessionStatus,
  getTransferHistory,
  isAutoSyncEnabled,
  isFlickNativeAvailable,
  openAccessibilitySettings,
  pairWithQrJson,
  rebeamHistoryText,
  sendClipboardText,
  setPaused,
  startBackgroundService,
  stopBackgroundService,
  unpairPeer,
  type MobileTransferHistoryItem,
  type SessionStatus,
} from "./modules/flick-native";

const VIOLET = "#7C3AED";
const VIOLET_DEEP = "#6D28D9";
const VIOLET_SOFT = "#EDE9FE";
const INK = "#141416";
const INK_MUTED = "#6B6862";
const PAPER = "#FAF9F6";
const SURFACE = "#FFFFFF";
const HAIRLINE = "#E5E3DC";

const EMERALD_INK = "#15803D";
const EMERALD_DOT = "#22C55E";
const EMERALD_SOFT = "#ECFDF5";
const EMERALD_BORDER = "#BBF7D0";

const AMBER_INK = "#B45309";
const AMBER_DOT = "#F59E0B";
const AMBER_SOFT = "#FFFBEB";
const AMBER_BORDER = "#FDE68A";

const DANGER_INK = "#B91C1C";
const DANGER_SOFT = "#FEF2F2";
const DANGER_BORDER = "#FECACA";

const STONE_SOFT = "#F4F3EE";
const STONE_DOT = "#A8A29E";

type PairingPhase =
  | { kind: "idle" }
  | { kind: "pairing"; peerName: string }
  | { kind: "error"; message: string };

type FeedbackState = {
  tone: "info" | "success" | "error";
  text: string;
} | null;

function formatLocalTime(date: Date): string {
  return date.toLocaleTimeString([], {
    hour: "numeric",
    minute: "2-digit",
  });
}

function getDefaultDeviceName(): string {
  if (Platform.OS === "android") {
    const constants = Platform.constants as {
      Brand?: string;
      Model?: string;
    };
    const combined = [constants.Brand, constants.Model]
      .filter((part): part is string => Boolean(part && part.trim().length > 0))
      .join(" ")
      .trim();
    return combined || "Android Phone";
  }
  return "Mobile Device";
}

function extractErrorMessage(err: unknown): string {
  if (err instanceof Error && err.message.trim().length > 0) {
    return err.message;
  }
  return String(err || "Something went wrong");
}

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export default function App() {
  const [fontsLoaded] = useFonts({
    "Caveat-SemiBold": require("./assets/fonts/Caveat-SemiBold.ttf"),
    "Caveat-Bold": require("./assets/fonts/Caveat-Bold.ttf"),
  });

  const [clock, setClock] = useState(() => formatLocalTime(new Date()));
  const [pairedPeer, setPairedPeer] = useState<PairedPeer | null>(null);
  const [loadingPeer, setLoadingPeer] = useState(true);
  const [sessionStatus, setSessionStatus] = useState<SessionStatus>({
    status: "unpaired",
  });
  const [autoSync, setAutoSync] = useState(true);
  const [bgAutoSyncEnabled, setBgAutoSyncEnabled] = useState(false);
  const [feedback, setFeedback] = useState<FeedbackState>(null);
  const [history, setHistory] = useState<MobileTransferHistoryItem[]>([]);
  const [historyQuery, setHistoryQuery] = useState("");
  const [copiedHistoryId, setCopiedHistoryId] = useState<string | null>(null);

  const [scannerOpen, setScannerOpen] = useState(false);
  const [pairingPhase, setPairingPhase] = useState<PairingPhase>({
    kind: "idle",
  });
  const [permission, requestPermission] = useCameraPermissions();
  const scanLockRef = useRef(false);

  useEffect(() => {
    const timer = setInterval(() => {
      setClock(formatLocalTime(new Date()));
    }, 10_000);
    return () => clearInterval(timer);
  }, []);

  const refreshSessionStatus = useCallback(async () => {
    if (!isFlickNativeAvailable()) {
      return;
    }
    try {
      const next = await getSessionStatus();
      setSessionStatus(next);
      if (next.status === "paused") {
        setAutoSync(false);
      } else if (next.status === "connected" || next.status === "searching") {
        setAutoSync(true);
      }
    } catch {
      // Ignore transient status poll errors.
    }
  }, []);

  const refreshAutoSyncPermission = useCallback(async () => {
    if (!isFlickNativeAvailable()) {
      setBgAutoSyncEnabled(false);
      return;
    }
    try {
      const enabled = await isAutoSyncEnabled();
      setBgAutoSyncEnabled(enabled);
    } catch {
      // Ignore transient lookup errors.
    }
  }, []);

  const refreshHistory = useCallback(async () => {
    if (!isFlickNativeAvailable()) {
      return;
    }
    try {
      const items = await getTransferHistory();
      setHistory(items);
    } catch {
      // Ignore transient history read errors.
    }
  }, []);

  const loadPairedPeer = useCallback(async () => {
    setLoadingPeer(true);
    try {
      const peer = await getPairedPeer();
      setPairedPeer(peer);
      if (peer && isFlickNativeAvailable()) {
        try {
          await startBackgroundService();
        } catch {
          // Fall back to direct connect if OS blocks foreground service start.
        }
        await connectToPairedPeer();
        await refreshSessionStatus();
      } else {
        setSessionStatus({ status: peer ? "searching" : "unpaired" });
      }
    } catch {
      setFeedback({
        tone: "error",
        text: "Couldn't load your saved PC. Try scanning the QR code again.",
      });
    } finally {
      setLoadingPeer(false);
    }
  }, [refreshSessionStatus]);

  useEffect(() => {
    void loadPairedPeer();
    void refreshAutoSyncPermission();
    void refreshHistory();
  }, [loadPairedPeer, refreshAutoSyncPermission, refreshHistory]);

  useEffect(() => {
    const subscription = AppState.addEventListener("change", (nextState) => {
      if (nextState === "active") {
        void refreshAutoSyncPermission();
        void refreshSessionStatus();
        void refreshHistory();
      }
    });
    return () => subscription.remove();
  }, [refreshAutoSyncPermission, refreshSessionStatus, refreshHistory]);

  useEffect(() => {
    if (!pairedPeer || !isFlickNativeAvailable()) {
      return;
    }
    void refreshSessionStatus();
    void refreshHistory();
    const timer = setInterval(() => {
      void refreshSessionStatus();
      void refreshHistory();
    }, 1500);
    return () => clearInterval(timer);
  }, [pairedPeer, refreshSessionStatus, refreshHistory]);

  useEffect(() => {
    if (!feedback || feedback.tone !== "success") {
      return;
    }
    const timer = setTimeout(() => {
      setFeedback((current) => (current?.tone === "success" ? null : current));
    }, 3500);
    return () => clearTimeout(timer);
  }, [feedback]);

  const handleOpenScanner = async () => {
    setFeedback(null);
    setPairingPhase({ kind: "idle" });
    scanLockRef.current = false;

    if (!permission?.granted) {
      const result = await requestPermission();
      if (!result.granted) {
        setFeedback({
          tone: "error",
          text: "Allow camera access so Flick can scan your PC's QR code.",
        });
        return;
      }
    }

    setScannerOpen(true);
  };

  const handleCloseScanner = () => {
    scanLockRef.current = false;
    setPairingPhase({ kind: "idle" });
    setScannerOpen(false);
  };

  const handleRetryScan = () => {
    scanLockRef.current = false;
    setPairingPhase({ kind: "idle" });
  };

  const handleBarcodeScanned = async (scan: BarcodeScanningResult) => {
    if (scanLockRef.current) return;
    scanLockRef.current = true;

    const rawData = scan.data?.trim() ?? "";
    if (!rawData) {
      setPairingPhase({
        kind: "error",
        message:
          "Couldn't read that QR code. Point at the Flick code on your PC.",
      });
      return;
    }

    let parsedJson: unknown;
    try {
      parsedJson = JSON.parse(rawData);
    } catch {
      setPairingPhase({
        kind: "error",
        message:
          "That isn't a Flick QR code. Open Flick on your PC to show the code.",
      });
      return;
    }

    const validated = QrPairingPayloadSchema.safeParse(parsedJson);
    if (!validated.success) {
      setPairingPhase({
        kind: "error",
        message:
          "This QR code isn't recognized by Flick. Generate a new one on your PC.",
      });
      return;
    }

    const payload = validated.data;
    if (Date.now() > payload.expiresAtMs) {
      setPairingPhase({
        kind: "error",
        message: "This QR code expired. Refresh it on your PC and try again.",
      });
      return;
    }

    setPairingPhase({
      kind: "pairing",
      peerName: payload.deviceName,
    });

    try {
      const result = await pairWithQrJson(rawData, getDefaultDeviceName());
      const persisted = await getPairedPeer();
      setPairedPeer(
        persisted ?? {
          deviceId: result.deviceId,
          deviceName: result.deviceName,
          platform: payload.platform,
          certFingerprint: result.certFingerprint,
          lastKnownIp: result.host || payload.ip,
          lastKnownPort: result.port || payload.port,
          pairedAtMs: Date.now(),
        },
      );
      setScannerOpen(false);
      setPairingPhase({ kind: "idle" });
      scanLockRef.current = false;
      setFeedback({
        tone: "success",
        text: `Paired with ${result.deviceName}.`,
      });
      if (isFlickNativeAvailable()) {
        try {
          await startBackgroundService();
        } catch {
          // Fall back to direct connect if OS blocks foreground service start.
        }
        try {
          await connectToPairedPeer();
          await refreshSessionStatus();
        } catch {
          // Background reconnect loop will retry automatically.
        }
      }
    } catch (err) {
      setPairingPhase({
        kind: "error",
        message: `Couldn't connect to ${payload.deviceName}. Make sure both devices are on the same Wi-Fi. (${extractErrorMessage(err)})`,
      });
    }
  };

  const handleSendCopiedText = async () => {
    if (!pairedPeer) {
      setFeedback({
        tone: "info",
        text: "Scan your PC's QR code first to start sending text.",
      });
      return;
    }

    if (!autoSync || sessionStatus.status === "paused") {
      setFeedback({
        tone: "info",
        text: "Auto-Sync is paused. Turn it back on to send copied text.",
      });
      return;
    }

    if (sessionStatus.status !== "connected") {
      setFeedback({
        tone: "info",
        text: sessionStatus.lastError
          ? `Still connecting to ${pairedPeer.deviceName} (${sessionStatus.lastError}).`
          : `Still connecting to ${pairedPeer.deviceName}… Check that both devices are on the same Wi-Fi.`,
      });
      if (isFlickNativeAvailable()) {
        void connectToPairedPeer();
      }
      return;
    }

    try {
      const text = await Clipboard.getStringAsync();
      if (!text.trim()) {
        setFeedback({
          tone: "info",
          text: "Nothing copied yet — copy some text first.",
        });
        return;
      }

      const sent = await sendClipboardText(text);
      if (!sent) {
        setFeedback({
          tone: "info",
          text: `Already synced with ${pairedPeer.deviceName}.`,
        });
        return;
      }

      setFeedback({
        tone: "success",
        text: `Sent to ${pairedPeer.deviceName}.`,
      });
      void refreshHistory();
    } catch {
      setFeedback({
        tone: "error",
        text: `Couldn't reach ${pairedPeer.deviceName}. Make sure both are on the same Wi-Fi.`,
      });
    }
  };

  const handleToggleAutoSync = async (nextValue: boolean) => {
    setAutoSync(nextValue);
    setFeedback(null);
    if (!isFlickNativeAvailable()) {
      return;
    }
    try {
      await setPaused(!nextValue);
      await refreshSessionStatus();
    } catch {
      setFeedback({
        tone: "error",
        text: "Couldn't update Auto-Sync right now.",
      });
    }
  };

  const handleOpenAccessibilitySettings = async () => {
    if (!isFlickNativeAvailable()) {
      return;
    }
    try {
      await openAccessibilitySettings();
    } catch {
      setFeedback({
        tone: "error",
        text: "Couldn't open Android Accessibility Settings.",
      });
    }
  };

  const handleDisconnect = async () => {
    if (!pairedPeer || !isFlickNativeAvailable()) {
      return;
    }
    try {
      await stopBackgroundService();
      await disconnectPeer();
      await refreshSessionStatus();
      setFeedback({
        tone: "info",
        text: `Disconnected from ${pairedPeer.deviceName}.`,
      });
    } catch {
      setFeedback({
        tone: "error",
        text: `Couldn't disconnect from ${pairedPeer.deviceName}.`,
      });
    }
  };

  const handleReconnect = async () => {
    if (!pairedPeer || !isFlickNativeAvailable()) {
      return;
    }
    try {
      try {
        await startBackgroundService();
      } catch {
        // Continue with direct socket connection even if OS restricts foreground service start.
      }
      await connectToPairedPeer();
      await refreshSessionStatus();
      setFeedback({
        tone: "info",
        text: `Reconnecting to ${pairedPeer.deviceName}…`,
      });
    } catch {
      setFeedback({
        tone: "error",
        text: `Couldn't reconnect to ${pairedPeer.deviceName}.`,
      });
    }
  };

  const handleUnpair = async () => {
    if (!pairedPeer || !isFlickNativeAvailable()) {
      return;
    }
    const previousName = pairedPeer.deviceName;
    try {
      await unpairPeer();
      setPairedPeer(null);
      setSessionStatus({ status: "unpaired" });
      setAutoSync(true);
      setFeedback({
        tone: "info",
        text: `Unpaired from ${previousName}.`,
      });
    } catch {
      setFeedback({
        tone: "error",
        text: `Couldn't unpair ${previousName}.`,
      });
    }
  };

  const handleCopyHistoryItem = async (item: MobileTransferHistoryItem) => {
    const copyValue = item.previewText ?? item.fileName;
    if (!copyValue) return;
    try {
      await Clipboard.setStringAsync(copyValue);
      setCopiedHistoryId(item.id);
      setTimeout(() => {
        setCopiedHistoryId((cur) => (cur === item.id ? null : cur));
      }, 1400);
    } catch {
      setFeedback({
        tone: "error",
        text: "Couldn't copy item to clipboard.",
      });
    }
  };

  const handleRebeamHistoryItem = async (item: MobileTransferHistoryItem) => {
    if (!item.previewText) return;
    if (!pairedPeer) {
      setFeedback({
        tone: "info",
        text: "Pair your PC first to re-beam items.",
      });
      return;
    }
    if (sessionStatus.status !== "connected") {
      setFeedback({
        tone: "info",
        text: `Still connecting to ${pairedPeer.deviceName}…`,
      });
      return;
    }
    try {
      const sent = await rebeamHistoryText(item.previewText);
      if (sent) {
        setFeedback({
          tone: "success",
          text: `Re-beamed to ${pairedPeer.deviceName}.`,
        });
        void refreshHistory();
      } else {
        setFeedback({
          tone: "info",
          text: "Auto-Sync is paused. Resume it to re-beam.",
        });
      }
    } catch {
      setFeedback({
        tone: "error",
        text: `Couldn't re-beam to ${pairedPeer.deviceName}.`,
      });
    }
  };

  const handleClearHistory = async () => {
    try {
      await clearTransferHistory();
      setHistory([]);
      setHistoryQuery("");
    } catch {
      setFeedback({
        tone: "error",
        text: "Couldn't clear history.",
      });
    }
  };

  const filteredHistory = useMemo(() => {
    const q = historyQuery.trim().toLowerCase();
    if (!q) return history;
    return history.filter((item) => {
      const haystack = [item.previewText, item.fileName, item.peerName, item.kind]
        .filter(Boolean)
        .join(" ")
        .toLowerCase();
      return haystack.includes(q);
    });
  }, [history, historyQuery]);

  const effectiveStatus = loadingPeer
    ? "checking"
    : !pairedPeer
      ? "unpaired"
      : sessionStatus.status === "disconnected"
        ? "disconnected"
        : !autoSync || sessionStatus.status === "paused"
          ? "paused"
          : sessionStatus.status === "connected"
            ? "connected"
            : "searching";

  const roundedLatency =
    sessionStatus.latencyMs !== undefined
      ? Math.round(sessionStatus.latencyMs)
      : undefined;

  const statusBadgeLabel =
    effectiveStatus === "checking"
      ? "Checking…"
      : effectiveStatus === "connected"
        ? roundedLatency !== undefined
          ? `Live · ${roundedLatency}ms`
          : "Live"
        : effectiveStatus === "disconnected"
          ? "Disconnected"
          : effectiveStatus === "paused"
            ? "Paused"
            : effectiveStatus === "searching"
              ? "Connecting…"
              : "Not paired";

  const heroHeadline =
    effectiveStatus === "checking"
      ? `it’s ${clock} · checking Wi-Fi…`
      : effectiveStatus === "connected" && pairedPeer
        ? roundedLatency !== undefined
          ? `it’s ${clock} · ${pairedPeer.deviceName} is ${roundedLatency}ms away`
          : `it’s ${clock} · ${pairedPeer.deviceName} is live`
        : effectiveStatus === "disconnected" && pairedPeer
          ? `it’s ${clock} · ${pairedPeer.deviceName} is disconnected`
          : effectiveStatus === "paused" && pairedPeer
            ? `it’s ${clock} · ${pairedPeer.deviceName} is paused`
            : effectiveStatus === "searching" && pairedPeer
              ? `it’s ${clock} · looking for ${pairedPeer.deviceName}…`
              : `it’s ${clock} · ready to pair`;

  const peerEyebrow = "PAIRED PC";

  const peerEyebrowStyle = styles.eyebrowSearching;

  const helperCopy =
    effectiveStatus === "connected" && pairedPeer
      ? `Sends your latest copied text straight to ${pairedPeer.deviceName}.`
      : effectiveStatus === "disconnected" && pairedPeer
        ? `Disconnected from ${pairedPeer.deviceName}. Tap Reconnect to resume.`
        : effectiveStatus === "paused"
          ? "Auto-Sync is paused. Turn it back on below to send copied text."
          : pairedPeer
            ? `Waiting for ${pairedPeer.deviceName} on your local Wi-Fi.`
            : "";

  return (
    <SafeAreaView style={styles.safeArea}>
      <StatusBar barStyle="light-content" backgroundColor={VIOLET} />

      <ScrollView
        style={styles.scrollView}
        contentContainerStyle={styles.scrollContent}
        keyboardShouldPersistTaps="handled"
        showsVerticalScrollIndicator={false}
      >
        {/* Electric-Violet Editorial Hero Band */}
        <View style={styles.heroBand}>
          <View style={styles.heroTopBar}>
            <View style={styles.brandRow}>
              <View style={styles.brandMark}>
                <Text style={styles.brandMarkIcon}>⚡</Text>
              </View>
              <Text style={styles.brandName} numberOfLines={1}>
                Flick
              </Text>
            </View>

            <Text style={styles.heroBadgeText} numberOfLines={1}>
              {statusBadgeLabel}
            </Text>
          </View>

          <View style={styles.heroHeadlineWrap}>
            <Text
              style={[
                styles.heroHeadline,
                fontsLoaded && styles.heroHeadlineHand,
              ]}
            >
              {heroHeadline}
            </Text>
            <Text style={styles.heroSubline}>
              Local Wi-Fi clipboard · direct &amp; private
            </Text>
          </View>
        </View>

        {/* Paper Workspace Below Hero */}
        <View style={styles.body}>
          {!isFlickNativeAvailable() && (
            <View style={styles.noticeBar}>
              <Text style={styles.noticeTitle}>Preview build needed</Text>
              <Text style={styles.noticeBody}>
                Install the Android preview app to connect with your PC over
                Wi-Fi.
              </Text>
            </View>
          )}

          {/* Crisp Single-Surface Main Panel */}
          <View style={styles.panel}>
            {loadingPeer ? (
              <View style={styles.loadingState}>
                <ActivityIndicator color={VIOLET} />
                <Text style={styles.loadingText}>Checking connection…</Text>
              </View>
            ) : pairedPeer ? (
              <>
                <View style={styles.panelSection}>
                  <View style={styles.peerHeaderRow}>
                    <View style={styles.peerHeaderCopy}>
                      <Text style={[styles.eyebrow, peerEyebrowStyle]}>
                        {peerEyebrow}
                      </Text>
                      <Text style={styles.peerName} numberOfLines={1}>
                        {pairedPeer.deviceName}
                      </Text>
                    </View>
                  </View>

                  <View style={styles.actionBlock}>
                    {effectiveStatus === "disconnected" ? (
                      <Pressable
                        style={({ pressed }) => [
                          styles.primaryButton,
                          pressed && styles.primaryButtonPressed,
                        ]}
                        onPress={() => {
                          void handleReconnect();
                        }}
                      >
                        <Text style={styles.primaryButtonLabel}>Reconnect</Text>
                      </Pressable>
                    ) : (
                      <Pressable
                        style={({ pressed }) => [
                          styles.primaryButton,
                          pressed && styles.primaryButtonPressed,
                        ]}
                        onPress={handleSendCopiedText}
                      >
                        <Text style={styles.primaryButtonLabel}>
                          Send Copied Text
                        </Text>
                      </Pressable>
                    )}
                    <Text style={styles.helperText}>{helperCopy}</Text>
                  </View>

                  {feedback && (
                    <View
                      style={[
                        styles.feedbackBanner,
                        feedback.tone === "success" && styles.feedbackSuccess,
                        feedback.tone === "error" && styles.feedbackError,
                        feedback.tone === "info" && styles.feedbackInfo,
                      ]}
                    >
                      <Text
                        style={[
                          styles.feedbackText,
                          feedback.tone === "success" &&
                            styles.feedbackTextSuccess,
                          feedback.tone === "error" && styles.feedbackTextError,
                        ]}
                      >
                        {feedback.text}
                      </Text>
                      <Pressable onPress={() => setFeedback(null)} hitSlop={8}>
                        <Text style={styles.feedbackDismiss}>✕</Text>
                      </Pressable>
                    </View>
                  )}
                </View>

                <View style={styles.divider} />

                {/* Clean Horizontal Auto-Sync Row (No Nested Box-in-Box) */}
                <View style={styles.syncRow}>
                  <View style={styles.syncCopy}>
                    <Text style={styles.syncTitle}>Auto-Sync</Text>
                    <Text style={styles.syncSubtitle}>
                      {autoSync
                        ? "Sync copied text automatically"
                        : "Paused — turn on to resume"}
                    </Text>
                  </View>
                  <Switch
                    value={autoSync}
                    onValueChange={(nextValue) => {
                      void handleToggleAutoSync(nextValue);
                    }}
                    trackColor={{ false: "#D6D3CD", true: VIOLET_SOFT }}
                    thumbColor={autoSync ? VIOLET : "#A8A29E"}
                  />
                </View>

                <View style={styles.divider} />

                {/* Background Auto-Sync (WhatsApp & all apps) + Quick Settings Tile note */}
                <View style={styles.bgSyncRow}>
                  <View style={styles.syncCopy}>
                    <View style={styles.bgSyncTitleRow}>
                      <Text style={styles.syncTitle}>
                        Background Auto-Sync
                      </Text>
                      <View
                        style={[
                          styles.bgStatusPill,
                          bgAutoSyncEnabled
                            ? styles.bgStatusPillActive
                            : styles.bgStatusPillOff,
                        ]}
                      >
                        <Text
                          style={[
                            styles.bgStatusPillText,
                            bgAutoSyncEnabled
                              ? styles.bgStatusPillTextActive
                              : styles.bgStatusPillTextOff,
                          ]}
                        >
                          {bgAutoSyncEnabled ? "Active" : "Off"}
                        </Text>
                      </View>
                    </View>
                    <Text style={styles.syncSubtitle}>
                      {bgAutoSyncEnabled
                        ? "Copies in WhatsApp & other apps sync silently. You can also use the “Flick Clipboard” Quick Settings Tile."
                        : "Enable Accessibility Auto-Sync for WhatsApp & all apps, or add the “Flick Clipboard” Quick Settings Tile."}
                    </Text>
                  </View>

                  <Pressable
                    style={({ pressed }) => [
                      styles.enableButton,
                      bgAutoSyncEnabled && styles.enableButtonSecondary,
                      pressed && styles.switchPcButtonPressed,
                    ]}
                    onPress={() => {
                      void handleOpenAccessibilitySettings();
                    }}
                  >
                    <Text
                      style={[
                        styles.enableButtonLabel,
                        bgAutoSyncEnabled && styles.enableButtonLabelSecondary,
                      ]}
                    >
                      {bgAutoSyncEnabled ? "Settings" : "Enable"}
                    </Text>
                  </Pressable>
                </View>
              </>
            ) : (
              <View style={styles.emptySection}>
                <Text
                  style={[
                    styles.emptyKicker,
                    fontsLoaded && styles.emptyKickerHand,
                  ]}
                >
                  quick setup
                </Text>
                <Text style={styles.emptyTitle}>Connect your Windows PC</Text>
                <Text style={styles.emptySubtitle}>
                  Open Flick on your PC and scan the QR code to share copied
                  text directly over Wi-Fi.
                </Text>

                <Pressable
                  style={({ pressed }) => [
                    styles.primaryButton,
                    styles.fullWidthButton,
                    pressed && styles.primaryButtonPressed,
                  ]}
                  onPress={handleOpenScanner}
                >
                  <Text style={styles.primaryButtonLabel}>
                    Scan PC QR Code
                  </Text>
                </Pressable>

                {feedback && (
                  <View
                    style={[
                      styles.feedbackBanner,
                      styles.fullWidthFeedback,
                      feedback.tone === "error"
                        ? styles.feedbackError
                        : styles.feedbackInfo,
                    ]}
                  >
                    <Text
                      style={[
                        styles.feedbackText,
                        feedback.tone === "error" && styles.feedbackTextError,
                      ]}
                    >
                      {feedback.text}
                    </Text>
                    <Pressable onPress={() => setFeedback(null)} hitSlop={8}>
                      <Text style={styles.feedbackDismiss}>✕</Text>
                    </Pressable>
                  </View>
                )}
              </View>
            )}
          </View>

          {/* Recent Transfer History */}
          {(pairedPeer || history.length > 0) && (
            <View style={styles.historyPanel}>
              <View style={styles.historyHeader}>
                <Text style={styles.historyEyebrow}>
                  RECENT HISTORY · {history.length}
                </Text>
                {history.length > 0 && (
                  <Pressable
                    style={({ pressed }) => [
                      styles.historyClearButton,
                      pressed && styles.switchPcButtonPressed,
                    ]}
                    onPress={() => {
                      void handleClearHistory();
                    }}
                  >
                    <Text style={styles.historyClearText}>Clear</Text>
                  </Pressable>
                )}
              </View>

              {history.length > 0 && (
                <TextInput
                  style={styles.historySearchInput}
                  value={historyQuery}
                  onChangeText={setHistoryQuery}
                  placeholder="Search history…"
                  placeholderTextColor={INK_MUTED}
                  autoCapitalize="none"
                  autoCorrect={false}
                />
              )}

              {filteredHistory.length === 0 ? (
                <Text style={styles.historyEmpty}>
                  {historyQuery.trim()
                    ? `No matches for "${historyQuery.trim()}".`
                    : "Recent text, screenshots, and files will appear here."}
                </Text>
              ) : (
                <View style={styles.historyList}>
                  {filteredHistory.map((item, idx) => {
                    const isIncoming = item.direction === "incoming";
                    const isCopied = copiedHistoryId === item.id;
                    const label = item.fileName ?? item.previewText ?? "(empty)";
                    return (
                      <View
                        key={item.id}
                        style={[
                          styles.historyRow,
                          idx > 0 && styles.historyRowBorder,
                        ]}
                      >
                        <View style={styles.historyRowMain}>
                          <Text style={styles.historyTitle} numberOfLines={1}>
                            {isIncoming ? "↓ " : "↑ "}
                            {label}
                          </Text>
                          <Text style={styles.historyMeta} numberOfLines={1}>
                            {isIncoming ? item.peerName : `To ${item.peerName}`} ·{" "}
                            {formatSize(item.sizeBytes)} · {item.elapsedMs}ms
                          </Text>
                        </View>

                        <View style={styles.historyRowActions}>
                          {item.kind === "text" && item.previewText ? (
                            <Pressable
                              style={({ pressed }) => [
                                styles.historyActionBtn,
                                styles.historyRebeamBtn,
                                pressed && styles.switchPcButtonPressed,
                              ]}
                              onPress={() => {
                                void handleRebeamHistoryItem(item);
                              }}
                            >
                              <Text style={styles.historyRebeamText}>Re-Beam</Text>
                            </Pressable>
                          ) : null}

                          <Pressable
                            style={({ pressed }) => [
                              styles.historyActionBtn,
                              isCopied && styles.historyCopiedBtn,
                              pressed && styles.switchPcButtonPressed,
                            ]}
                            onPress={() => {
                              void handleCopyHistoryItem(item);
                            }}
                          >
                            <Text
                              style={[
                                styles.historyActionText,
                                isCopied && styles.historyCopiedText,
                              ]}
                            >
                              {isCopied ? "Copied" : "Copy"}
                            </Text>
                          </Pressable>
                        </View>
                      </View>
                    );
                  })}
                </View>
              )}
            </View>
          )}

          {/* Clean Footer Bar */}
          {pairedPeer && (
            <View style={styles.footerBar}>
              <Text style={styles.footerDevice} numberOfLines={1}>
                {pairedPeer.deviceName} · Wi-Fi
              </Text>

              <View style={styles.footerActions}>
                {effectiveStatus === "disconnected" ? (
                  <Pressable
                    style={({ pressed }) => [
                      styles.switchPcButton,
                      pressed && styles.switchPcButtonPressed,
                    ]}
                    onPress={() => {
                      void handleReconnect();
                    }}
                  >
                    <Text style={styles.switchPcLabel}>Reconnect</Text>
                  </Pressable>
                ) : (
                  <Pressable
                    style={({ pressed }) => [
                      styles.switchPcButton,
                      pressed && styles.switchPcButtonPressed,
                    ]}
                    onPress={() => {
                      void handleDisconnect();
                    }}
                  >
                    <Text style={styles.switchPcLabel}>Disconnect</Text>
                  </Pressable>
                )}

                <Pressable
                  style={({ pressed }) => [
                    styles.switchPcButton,
                    pressed && styles.switchPcButtonPressed,
                  ]}
                  onPress={handleOpenScanner}
                >
                  <Text style={styles.switchPcLabel}>Switch PC</Text>
                </Pressable>

                <Pressable
                  style={({ pressed }) => [
                    styles.unpairButton,
                    pressed && styles.unpairButtonPressed,
                  ]}
                  onPress={() => {
                    void handleUnpair();
                  }}
                >
                  <Text style={styles.unpairLabel}>Unpair</Text>
                </Pressable>
              </View>
            </View>
          )}
        </View>
      </ScrollView>

      {/* Full-Screen QR Scanner Modal */}
      <Modal
        visible={scannerOpen}
        animationType="slide"
        presentationStyle="fullScreen"
        onRequestClose={handleCloseScanner}
      >
        <SafeAreaView style={styles.scannerRoot}>
          <StatusBar barStyle="light-content" backgroundColor={INK} />

          <View style={styles.scannerTopBar}>
            <View style={styles.scannerHeaderCopy}>
              <Text style={styles.scannerTitle}>Scan PC QR Code</Text>
              <Text style={styles.scannerSubtitle}>
                Keep both devices on the same Wi-Fi
              </Text>
            </View>
            <Pressable
              style={({ pressed }) => [
                styles.closeButton,
                pressed && styles.closeButtonPressed,
              ]}
              onPress={handleCloseScanner}
            >
              <Text style={styles.closeButtonText}>Close</Text>
            </Pressable>
          </View>

          <View style={styles.cameraContainer}>
            <CameraView
              style={StyleSheet.absoluteFillObject}
              facing="back"
              barcodeScannerSettings={{ barcodeTypes: ["qr"] }}
              onBarcodeScanned={
                pairingPhase.kind === "idle" ? handleBarcodeScanned : undefined
              }
            />

            <View pointerEvents="none" style={styles.reticleOverlay}>
              <View style={styles.reticleFrame}>
                <View style={[styles.corner, styles.cornerTL]} />
                <View style={[styles.corner, styles.cornerTR]} />
                <View style={[styles.corner, styles.cornerBL]} />
                <View style={[styles.corner, styles.cornerBR]} />
              </View>
            </View>

            {pairingPhase.kind === "pairing" && (
              <View style={styles.scannerOverlaySheet}>
                <ActivityIndicator size="large" color={VIOLET} />
                <Text style={styles.overlayTitle}>
                  Connecting to {pairingPhase.peerName}…
                </Text>
                <Text style={styles.overlayBody}>
                  Setting up a secure local connection
                </Text>
              </View>
            )}

            {pairingPhase.kind === "error" && (
              <View style={styles.scannerOverlaySheet}>
                <Text style={styles.overlayErrorTitle}>Couldn't connect</Text>
                <Text style={styles.overlayBody}>{pairingPhase.message}</Text>
                <Pressable
                  style={({ pressed }) => [
                    styles.retryButton,
                    pressed && styles.primaryButtonPressed,
                  ]}
                  onPress={handleRetryScan}
                >
                  <Text style={styles.retryButtonText}>Scan Again</Text>
                </Pressable>
              </View>
            )}
          </View>
        </SafeAreaView>
      </Modal>
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: {
    flex: 1,
    backgroundColor: VIOLET,
  },
  scrollView: {
    flex: 1,
    backgroundColor: PAPER,
  },
  scrollContent: {
    flexGrow: 1,
  },
  heroBand: {
    backgroundColor: VIOLET,
    paddingHorizontal: 20,
    paddingTop: Platform.OS === "android" ? 16 : 10,
    paddingBottom: 28,
    borderBottomWidth: 1,
    borderBottomColor: VIOLET_DEEP,
  },
  heroTopBar: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 12,
  },
  brandRow: {
    flexDirection: "row",
    alignItems: "center",
    gap: 10,
    flexShrink: 1,
  },
  brandMark: {
    width: 32,
    height: 32,
    borderRadius: 6,
    backgroundColor: "rgba(255, 255, 255, 0.16)",
    borderWidth: 1,
    borderColor: "rgba(255, 255, 255, 0.28)",
    alignItems: "center",
    justifyContent: "center",
  },
  brandMarkIcon: {
    fontSize: 15,
    color: "#FFFFFF",
  },
  brandName: {
    fontSize: 18,
    fontWeight: "800",
    color: "#FFFFFF",
    letterSpacing: -0.3,
  },
  heroBadge: {
    flexShrink: 0,
    flexDirection: "row",
    alignItems: "center",
    gap: 6,
    paddingHorizontal: 10,
    paddingVertical: 5,
    borderRadius: 6,
    backgroundColor: "rgba(20, 20, 22, 0.22)",
    borderWidth: 1,
    borderColor: "rgba(255, 255, 255, 0.24)",
  },
  heroBadgeText: {
    fontSize: 12,
    fontWeight: "600",
    color: "#FFFFFF",
  },
  statusDot: {
    width: 6,
    height: 6,
    borderRadius: 3,
  },
  statusDotConnected: {
    backgroundColor: EMERALD_DOT,
  },
  statusDotSearching: {
    backgroundColor: "#C4B5FD",
  },
  statusDotPaused: {
    backgroundColor: AMBER_DOT,
  },
  statusDotNeutral: {
    backgroundColor: STONE_DOT,
  },
  heroHeadlineWrap: {
    marginTop: 22,
    gap: 6,
  },
  heroHeadline: {
    fontSize: 28,
    fontWeight: "700",
    lineHeight: 34,
    color: "#FFFFFF",
    transform: [{ rotate: "-1.5deg" }],
  },
  heroHeadlineHand: {
    fontFamily: "Caveat-Bold",
    fontWeight: "normal",
    fontSize: 38,
    lineHeight: 42,
    letterSpacing: 0.2,
  },
  heroSubline: {
    fontSize: 12,
    fontWeight: "500",
    color: "rgba(255, 255, 255, 0.78)",
    letterSpacing: 0.2,
  },
  body: {
    flex: 1,
    backgroundColor: PAPER,
    paddingHorizontal: 20,
    paddingTop: 20,
    paddingBottom: 32,
    gap: 16,
  },
  noticeBar: {
    backgroundColor: VIOLET_SOFT,
    borderWidth: 1,
    borderColor: "#DDD6FE",
    borderRadius: 8,
    paddingHorizontal: 14,
    paddingVertical: 12,
    gap: 2,
  },
  noticeTitle: {
    fontSize: 13,
    fontWeight: "700",
    color: VIOLET_DEEP,
  },
  noticeBody: {
    fontSize: 12,
    color: INK,
    lineHeight: 17,
  },
  panel: {
    backgroundColor: SURFACE,
    borderRadius: 10,
    borderWidth: 1,
    borderColor: HAIRLINE,
    overflow: "hidden",
  },
  panelSection: {
    padding: 20,
    gap: 18,
  },
  loadingState: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "center",
    gap: 10,
    paddingVertical: 32,
    paddingHorizontal: 20,
  },
  loadingText: {
    fontSize: 14,
    color: INK_MUTED,
    fontWeight: "500",
  },
  peerHeaderRow: {
    flexDirection: "row",
    alignItems: "flex-start",
    justifyContent: "space-between",
    gap: 12,
  },
  peerHeaderCopy: {
    flex: 1,
    gap: 3,
  },
  eyebrow: {
    fontSize: 11,
    fontWeight: "700",
    letterSpacing: 1,
  },
  eyebrowConnected: {
    color: EMERALD_INK,
  },
  eyebrowSearching: {
    color: VIOLET_DEEP,
  },
  eyebrowPaused: {
    color: AMBER_INK,
  },
  peerName: {
    fontSize: 26,
    fontWeight: "800",
    color: INK,
    letterSpacing: -0.5,
  },
  inlineStatusBadge: {
    flexShrink: 0,
    flexDirection: "row",
    alignItems: "center",
    gap: 6,
    paddingHorizontal: 9,
    paddingVertical: 5,
    borderRadius: 6,
    borderWidth: 1,
    borderColor: HAIRLINE,
    backgroundColor: STONE_SOFT,
    marginTop: 2,
  },
  inlineStatusConnected: {
    backgroundColor: EMERALD_SOFT,
    borderColor: EMERALD_BORDER,
  },
  inlineStatusSearching: {
    backgroundColor: VIOLET_SOFT,
    borderColor: "#DDD6FE",
  },
  inlineStatusPaused: {
    backgroundColor: AMBER_SOFT,
    borderColor: AMBER_BORDER,
  },
  inlineStatusText: {
    fontSize: 11,
    fontWeight: "700",
    color: INK_MUTED,
  },
  inlineStatusTextConnected: {
    color: EMERALD_INK,
  },
  inlineStatusTextSearching: {
    color: VIOLET_DEEP,
  },
  inlineStatusTextPaused: {
    color: AMBER_INK,
  },
  actionBlock: {
    gap: 8,
  },
  primaryButton: {
    backgroundColor: INK,
    borderRadius: 8,
    paddingVertical: 15,
    paddingHorizontal: 18,
    alignItems: "center",
    justifyContent: "center",
  },
  primaryButtonPressed: {
    opacity: 0.86,
  },
  primaryButtonLabel: {
    fontSize: 15,
    fontWeight: "700",
    color: "#FFFFFF",
    letterSpacing: -0.1,
  },
  helperText: {
    fontSize: 13,
    color: INK_MUTED,
    lineHeight: 18,
  },
  feedbackBanner: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 10,
    borderRadius: 6,
    borderWidth: 1,
    paddingHorizontal: 12,
    paddingVertical: 10,
  },
  feedbackSuccess: {
    backgroundColor: EMERALD_SOFT,
    borderColor: EMERALD_BORDER,
  },
  feedbackError: {
    backgroundColor: DANGER_SOFT,
    borderColor: DANGER_BORDER,
  },
  feedbackInfo: {
    backgroundColor: STONE_SOFT,
    borderColor: HAIRLINE,
  },
  feedbackText: {
    flex: 1,
    fontSize: 13,
    fontWeight: "600",
    color: INK,
    lineHeight: 18,
  },
  feedbackTextSuccess: {
    color: EMERALD_INK,
  },
  feedbackTextError: {
    color: DANGER_INK,
  },
  feedbackDismiss: {
    fontSize: 13,
    fontWeight: "700",
    color: INK_MUTED,
  },
  divider: {
    height: 1,
    backgroundColor: HAIRLINE,
  },
  syncRow: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 12,
    paddingHorizontal: 20,
    paddingVertical: 16,
  },
  syncCopy: {
    flex: 1,
    gap: 2,
  },
  syncTitle: {
    fontSize: 15,
    fontWeight: "700",
    color: INK,
  },
  syncSubtitle: {
    fontSize: 13,
    color: INK_MUTED,
    lineHeight: 18,
  },
  bgSyncRow: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 12,
    paddingHorizontal: 20,
    paddingVertical: 16,
  },
  bgSyncTitleRow: {
    flexDirection: "row",
    alignItems: "center",
    gap: 8,
    marginBottom: 2,
  },
  bgStatusPill: {
    paddingHorizontal: 7,
    paddingVertical: 2,
    borderRadius: 4,
    borderWidth: 1,
  },
  bgStatusPillActive: {
    backgroundColor: EMERALD_SOFT,
    borderColor: EMERALD_BORDER,
  },
  bgStatusPillOff: {
    backgroundColor: STONE_SOFT,
    borderColor: HAIRLINE,
  },
  bgStatusPillText: {
    fontSize: 11,
    fontWeight: "700",
  },
  bgStatusPillTextActive: {
    color: EMERALD_INK,
  },
  bgStatusPillTextOff: {
    color: INK_MUTED,
  },
  enableButton: {
    flexShrink: 0,
    backgroundColor: VIOLET,
    borderRadius: 6,
    paddingHorizontal: 14,
    paddingVertical: 8,
  },
  enableButtonSecondary: {
    backgroundColor: SURFACE,
    borderWidth: 1,
    borderColor: HAIRLINE,
  },
  enableButtonLabel: {
    fontSize: 13,
    fontWeight: "700",
    color: "#FFFFFF",
  },
  enableButtonLabelSecondary: {
    color: INK,
  },
  emptySection: {
    padding: 22,
    gap: 10,
  },
  emptyKicker: {
    fontSize: 16,
    fontWeight: "700",
    color: VIOLET,
  },
  emptyKickerHand: {
    fontFamily: "Caveat-SemiBold",
    fontWeight: "normal",
    fontSize: 24,
    lineHeight: 26,
  },
  emptyTitle: {
    fontSize: 22,
    fontWeight: "800",
    color: INK,
    letterSpacing: -0.4,
  },
  emptySubtitle: {
    fontSize: 14,
    color: INK_MUTED,
    lineHeight: 20,
    marginBottom: 8,
  },
  fullWidthButton: {
    alignSelf: "stretch",
  },
  fullWidthFeedback: {
    alignSelf: "stretch",
    marginTop: 4,
  },
  footerBar: {
    gap: 10,
    paddingTop: 14,
    borderTopWidth: 1,
    borderTopColor: HAIRLINE,
  },
  footerDevice: {
    fontSize: 13,
    fontWeight: "500",
    color: INK_MUTED,
  },
  footerActions: {
    flexDirection: "row",
    flexWrap: "wrap",
    alignItems: "center",
    gap: 8,
  },
  switchPcButton: {
    flexShrink: 0,
    backgroundColor: SURFACE,
    borderWidth: 1,
    borderColor: HAIRLINE,
    borderRadius: 6,
    paddingHorizontal: 14,
    paddingVertical: 8,
  },
  switchPcButtonPressed: {
    backgroundColor: STONE_SOFT,
  },
  switchPcLabel: {
    fontSize: 13,
    fontWeight: "700",
    color: INK,
  },
  unpairButton: {
    flexShrink: 0,
    backgroundColor: DANGER_SOFT,
    borderWidth: 1,
    borderColor: DANGER_BORDER,
    borderRadius: 6,
    paddingHorizontal: 14,
    paddingVertical: 8,
  },
  unpairButtonPressed: {
    opacity: 0.8,
  },
  unpairLabel: {
    fontSize: 13,
    fontWeight: "700",
    color: DANGER_INK,
  },
  scannerRoot: {
    flex: 1,
    backgroundColor: INK,
  },
  scannerTopBar: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 12,
    paddingHorizontal: 20,
    paddingTop: Platform.OS === "android" ? 16 : 12,
    paddingBottom: 14,
    backgroundColor: INK,
    borderBottomWidth: 1,
    borderBottomColor: "#27272A",
  },
  scannerHeaderCopy: {
    flex: 1,
  },
  scannerTitle: {
    fontSize: 18,
    fontWeight: "800",
    color: PAPER,
    letterSpacing: -0.3,
  },
  scannerSubtitle: {
    fontSize: 13,
    color: "#A1A1AA",
    marginTop: 2,
  },
  closeButton: {
    flexShrink: 0,
    backgroundColor: "#27272A",
    borderWidth: 1,
    borderColor: "#3F3F46",
    borderRadius: 6,
    paddingHorizontal: 14,
    paddingVertical: 8,
  },
  closeButtonPressed: {
    opacity: 0.85,
  },
  closeButtonText: {
    fontSize: 13,
    fontWeight: "700",
    color: PAPER,
  },
  cameraContainer: {
    flex: 1,
    overflow: "hidden",
    backgroundColor: "#000000",
  },
  reticleOverlay: {
    ...StyleSheet.absoluteFillObject,
    alignItems: "center",
    justifyContent: "center",
  },
  reticleFrame: {
    width: 240,
    height: 240,
    position: "relative",
  },
  corner: {
    position: "absolute",
    width: 30,
    height: 30,
    borderColor: VIOLET,
  },
  cornerTL: {
    top: 0,
    left: 0,
    borderTopWidth: 3,
    borderLeftWidth: 3,
    borderTopLeftRadius: 4,
  },
  cornerTR: {
    top: 0,
    right: 0,
    borderTopWidth: 3,
    borderRightWidth: 3,
    borderTopRightRadius: 4,
  },
  cornerBL: {
    bottom: 0,
    left: 0,
    borderBottomWidth: 3,
    borderLeftWidth: 3,
    borderBottomLeftRadius: 4,
  },
  cornerBR: {
    bottom: 0,
    right: 0,
    borderBottomWidth: 3,
    borderRightWidth: 3,
    borderBottomRightRadius: 4,
  },
  scannerOverlaySheet: {
    position: "absolute",
    left: 20,
    right: 20,
    bottom: 28,
    backgroundColor: INK,
    borderWidth: 1,
    borderColor: "#3F3F46",
    borderRadius: 10,
    padding: 20,
    alignItems: "center",
    gap: 8,
  },
  overlayTitle: {
    fontSize: 16,
    fontWeight: "700",
    color: PAPER,
    textAlign: "center",
  },
  overlayErrorTitle: {
    fontSize: 16,
    fontWeight: "700",
    color: "#FCA5A5",
    textAlign: "center",
  },
  overlayBody: {
    fontSize: 13,
    color: "#D4D4D8",
    textAlign: "center",
    lineHeight: 19,
  },
  retryButton: {
    marginTop: 6,
    backgroundColor: VIOLET,
    borderRadius: 8,
    paddingHorizontal: 20,
    paddingVertical: 10,
  },
  retryButtonText: {
    fontSize: 14,
    fontWeight: "700",
    color: "#FFFFFF",
  },
  historyPanel: {
    backgroundColor: SURFACE,
    borderWidth: 1,
    borderColor: HAIRLINE,
    borderRadius: 12,
    padding: 16,
    gap: 10,
  },
  historyHeader: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
  },
  historyEyebrow: {
    fontSize: 11,
    fontWeight: "700",
    letterSpacing: 0.8,
    color: INK_MUTED,
  },
  historyClearButton: {
    paddingHorizontal: 8,
    paddingVertical: 4,
    borderRadius: 6,
  },
  historyClearText: {
    fontSize: 12,
    fontWeight: "600",
    color: INK_MUTED,
  },
  historySearchInput: {
    backgroundColor: PAPER,
    borderWidth: 1,
    borderColor: HAIRLINE,
    borderRadius: 8,
    paddingHorizontal: 12,
    paddingVertical: 8,
    fontSize: 13,
    color: INK,
  },
  historyEmpty: {
    fontSize: 13,
    color: INK_MUTED,
    paddingVertical: 8,
  },
  historyList: {
    gap: 0,
  },
  historyRow: {
    flexDirection: "row",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 10,
    paddingVertical: 10,
  },
  historyRowBorder: {
    borderTopWidth: 1,
    borderTopColor: HAIRLINE,
  },
  historyRowMain: {
    flex: 1,
    gap: 2,
  },
  historyTitle: {
    fontSize: 13,
    fontWeight: "600",
    color: INK,
  },
  historyMeta: {
    fontSize: 11,
    color: INK_MUTED,
  },
  historyRowActions: {
    flexDirection: "row",
    alignItems: "center",
    gap: 6,
  },
  historyActionBtn: {
    borderWidth: 1,
    borderColor: HAIRLINE,
    backgroundColor: SURFACE,
    borderRadius: 999,
    paddingHorizontal: 10,
    paddingVertical: 5,
  },
  historyActionText: {
    fontSize: 11,
    fontWeight: "600",
    color: INK,
  },
  historyRebeamBtn: {
    borderColor: "#DDD6FE",
    backgroundColor: VIOLET_SOFT,
  },
  historyRebeamText: {
    fontSize: 11,
    fontWeight: "600",
    color: VIOLET_DEEP,
  },
  historyCopiedBtn: {
    borderColor: EMERALD_BORDER,
    backgroundColor: EMERALD_SOFT,
  },
  historyCopiedText: {
    color: EMERALD_INK,
  },
});
