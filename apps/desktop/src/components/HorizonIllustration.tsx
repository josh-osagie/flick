import { motion, useReducedMotion } from "framer-motion";

export function HorizonIllustration() {
  const prefersReducedMotion = useReducedMotion();

  return (
    <div className="pointer-events-none relative w-full overflow-hidden leading-none select-none">
      <svg
        viewBox="0 0 1440 156"
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
        className="block h-[92px] w-full sm:h-[124px] md:h-[144px]"
        preserveAspectRatio="xMidYMax slice"
        aria-hidden="true"
      >
        {/* Subtle sky dots / stars with gentle shimmer */}
        {[
          { cx: 196, cy: 46, r: 1.4, base: 0.4, delay: 0 },
          { cx: 428, cy: 30, r: 1.2, base: 0.32, delay: 1.1 },
          { cx: 672, cy: 24, r: 1.5, base: 0.38, delay: 0.5 },
          { cx: 964, cy: 36, r: 1.2, base: 0.35, delay: 1.8 },
          { cx: 1218, cy: 28, r: 1.4, base: 0.38, delay: 0.9 },
          { cx: 1372, cy: 52, r: 1.1, base: 0.3, delay: 2.2 },
        ].map((star, idx) =>
          prefersReducedMotion ? (
            <circle key={idx} cx={star.cx} cy={star.cy} r={star.r} fill="white" fillOpacity={star.base} />
          ) : (
            <motion.circle
              key={idx}
              cx={star.cx}
              cy={star.cy}
              r={star.r}
              fill="white"
              initial={{ opacity: star.base }}
              animate={{ opacity: [star.base * 0.45, star.base * 1.45, star.base * 0.45] }}
              transition={{
                duration: 3.6 + (idx % 3) * 0.8,
                delay: star.delay,
                repeat: Infinity,
                ease: "easeInOut",
              }}
            />
          ),
        )}

        {/* Little Sun (left) */}
        <g stroke="white" strokeOpacity="0.52" strokeWidth="1.2" strokeLinecap="round">
          <circle cx="88" cy="76" r="12" />
          <line x1="88" y1="56" x2="88" y2="51" />
          <line x1="88" y1="101" x2="88" y2="96" />
          <line x1="68" y1="76" x2="63" y2="76" />
          <line x1="113" y1="76" x2="108" y2="76" />
          <line x1="74" y1="62" x2="70" y2="58" />
          <line x1="106" y1="94" x2="102" y2="90" />
          <line x1="102" y1="62" x2="106" y2="58" />
          <line x1="70" y1="94" x2="74" y2="90" />
        </g>

        {/* Small geometric pines (left-mid) */}
        <g stroke="white" strokeOpacity="0.42" strokeWidth="1.2" strokeLinecap="round" strokeLinejoin="round">
          <path d="M188 139 L195 118 L202 139" />
          <path d="M208 139 L213 124 L218 139" />
        </g>

        {/* Minimalist Laptop */}
        <g stroke="white" strokeOpacity="0.62" strokeWidth="1.25" strokeLinecap="round" strokeLinejoin="round">
          <rect x="292" y="96" width="54" height="34" rx="3" />
          <line x1="298" y1="106" x2="318" y2="106" strokeOpacity="0.4" />
          <line x1="298" y1="113" x2="332" y2="113" strokeOpacity="0.3" />
          <line x1="298" y1="120" x2="314" y2="120" strokeOpacity="0.3" />
          <path d="M282 130 H356 L360 137 H278 Z" />
        </g>

        {/* Animated Wi-Fi Arcs radiating from Laptop */}
        <g stroke="white" strokeWidth="1.25" strokeLinecap="round" fill="none">
          <circle cx="365" cy="94" r="1.5" fill="white" fillOpacity="0.72" stroke="none" />
          {[
            { d: "M358 88 A12 12 0 0 1 372 88", delay: 0 },
            { d: "M353 81 A20 20 0 0 1 377 81", delay: 0.28 },
            { d: "M348 74 A28 28 0 0 1 382 74", delay: 0.56 },
          ].map((arc, idx) =>
            prefersReducedMotion ? (
              <path key={idx} d={arc.d} strokeOpacity={0.58 - idx * 0.12} />
            ) : (
              <motion.path
                key={idx}
                d={arc.d}
                initial={{ opacity: 0.16 }}
                animate={{ opacity: [0.16, 0.85, 0.16] }}
                transition={{
                  duration: 2.1,
                  delay: arc.delay,
                  repeat: Infinity,
                  ease: "easeInOut",
                }}
              />
            ),
          )}
        </g>

        {/* Dashed flight arc + gently drifting Paper Plane */}
        {prefersReducedMotion ? (
          <path
            d="M398 78 Q528 32 642 64"
            stroke="white"
            strokeOpacity="0.32"
            strokeWidth="1.15"
            strokeDasharray="3 5"
            strokeLinecap="round"
          />
        ) : (
          <motion.path
            d="M398 78 Q528 32 642 64"
            stroke="white"
            strokeOpacity="0.36"
            strokeWidth="1.15"
            strokeDasharray="3 5"
            strokeLinecap="round"
            animate={{ strokeDashoffset: [0, -16] }}
            transition={{ duration: 2.4, repeat: Infinity, ease: "linear" }}
          />
        )}

        <motion.g
          transform="translate(646, 52) rotate(12)"
          stroke="white"
          strokeOpacity="0.78"
          strokeWidth="1.25"
          strokeLinecap="round"
          strokeLinejoin="round"
          animate={
            prefersReducedMotion
              ? undefined
              : { y: [0, -3.5, 0], x: [0, 3, 0] }
          }
          transition={{ duration: 3.4, repeat: Infinity, ease: "easeInOut" }}
        >
          <path d="M0 10 L26 2 L14 21 L10 13 Z" />
          <path d="M10 13 L26 2" />
        </motion.g>

        {/* Dashed arc continuing to Phone */}
        {prefersReducedMotion ? (
          <path
            d="M684 72 Q756 90 812 88"
            stroke="white"
            strokeOpacity="0.28"
            strokeWidth="1.15"
            strokeDasharray="3 5"
            strokeLinecap="round"
          />
        ) : (
          <motion.path
            d="M684 72 Q756 90 812 88"
            stroke="white"
            strokeOpacity="0.32"
            strokeWidth="1.15"
            strokeDasharray="3 5"
            strokeLinecap="round"
            animate={{ strokeDashoffset: [0, -16] }}
            transition={{ duration: 2.4, repeat: Infinity, ease: "linear" }}
          />
        )}

        {/* Minimalist Smartphone */}
        <g stroke="white" strokeOpacity="0.62" strokeWidth="1.25" strokeLinecap="round" strokeLinejoin="round">
          <rect x="828" y="84" width="32" height="54" rx="5.5" />
          <line x1="840" y1="90" x2="848" y2="90" strokeOpacity="0.45" />
          <rect x="834" y="99" width="20" height="12" rx="2" strokeOpacity="0.35" />
          <line x1="835" y1="118" x2="852" y2="118" strokeOpacity="0.35" />
          <line x1="835" y1="124" x2="846" y2="124" strokeOpacity="0.28" />
          <line x1="839" y1="133" x2="849" y2="133" strokeOpacity="0.45" />
        </g>

        {/* Cozy little houses / studio */}
        <g stroke="white" strokeOpacity="0.44" strokeWidth="1.2" strokeLinecap="round" strokeLinejoin="round">
          <path d="M936 138 V116 L948 106 L960 116 V138" />
          <rect x="945" y="124" width="6" height="14" strokeOpacity="0.35" />
          <path d="M966 138 V121 L976 113 L986 121 V138" />
        </g>

        {/* Skyline Buildings */}
        <g stroke="white" strokeOpacity="0.5" strokeWidth="1.2" strokeLinecap="round" strokeLinejoin="round">
          <path d="M1066 139 V76 H1094 V139" />
          <line x1="1080" y1="76" x2="1080" y2="64" />
          <line x1="1073" y1="88" x2="1079" y2="88" strokeOpacity="0.4" />
          <line x1="1084" y1="88" x2="1088" y2="88" strokeOpacity="0.4" />
          <line x1="1073" y1="98" x2="1079" y2="98" strokeOpacity="0.4" />
          <line x1="1084" y1="98" x2="1088" y2="98" strokeOpacity="0.4" />
          <line x1="1073" y1="108" x2="1079" y2="108" strokeOpacity="0.4" />
          <line x1="1084" y1="108" x2="1088" y2="108" strokeOpacity="0.4" />
          <line x1="1073" y1="118" x2="1079" y2="118" strokeOpacity="0.4" />
          <line x1="1084" y1="118" x2="1088" y2="118" strokeOpacity="0.4" />
          <path d="M1094 139 V100 H1118 V139" />
          <line x1="1101" y1="110" x2="1111" y2="110" strokeOpacity="0.38" />
          <line x1="1101" y1="120" x2="1111" y2="120" strokeOpacity="0.38" />
          <path d="M1142 139 V120 H1172 V139" />
          <path d="M1146 120 A11 11 0 0 1 1168 120" />
        </g>

        {/* Palm Tree (right) */}
        <g stroke="white" strokeOpacity="0.54" strokeWidth="1.25" strokeLinecap="round" strokeLinejoin="round">
          <path d="M1316 140 Q1322 114 1330 92" />
          <path d="M1330 92 Q1315 84 1304 94" />
          <path d="M1330 92 Q1316 78 1310 78" />
          <path d="M1330 92 Q1334 76 1344 77" />
          <path d="M1330 92 Q1346 84 1356 95" />
          <path d="M1330 92 Q1342 94 1348 106" />
        </g>

        {/* Dark Charcoal Ground Fill Transitioning Seamlessly to #141416 */}
        <path
          d="M0 140 Q360 134 720 139 T1440 138 L1440 156 L0 156 Z"
          fill="#141416"
        />
        {/* Crisp Horizon Line */}
        <path
          d="M0 140 Q360 134 720 139 T1440 138"
          stroke="white"
          strokeOpacity="0.55"
          strokeWidth="1.25"
          fill="none"
        />
      </svg>
    </div>
  );
}
