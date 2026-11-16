const normalise = (text: string) =>
  text
    .toLowerCase()
    .normalize("NFD")
    .replace(/\p{M}/gu, "")
    .replaceAll("ß", "ss")
    .replace(/\s+/g, " ")
    .trim();

const venues = [
  "restaurant",
  "cafe",
  "bar",
  "pub",
  "bakery",
  "boulangerie",
  "bakkerij",
  "backerei",
  "pharmacy",
  "pharmacie",
  "apotheek",
  "apotheke",
  "supermarket",
  "supermarche",
  "supermarkt",
  "butcher",
  "boucherie",
  "slager",
  "atm",
  "bank",
  "post office",
  "poste",
  "postkantoor",
  "hospital",
  "hopital",
  "ziekenhuis",
  "krankenhaus",
  "doctor",
  "medecin",
  "huisarts",
  "arzt",
  "dentist",
  "dentiste",
  "tandarts",
  "zahnarzt",
  "vet",
  "veterinaire",
  "dierenarts",
  "hotel",
  "hostel",
  "campsite",
  "camping",
  "parking",
  "gas station",
  "petrol station",
  "tankstation",
  "tankstelle",
  "charging station",
  "laadpaal",
  "train station",
  "gare",
  "station",
  "bahnhof",
  "airport",
  "aeroport",
  "luchthaven",
  "flughafen",
  "bus stop",
  "bushalte",
  "library",
  "bibliotheque",
  "bibliotheek",
  "museum",
  "musee",
  "cinema",
  "kino",
  "theatre",
  "gym",
  "swimming pool",
  "piscine",
  "zwembad",
  "park",
  "playground",
  "speeltuin",
  "hairdresser",
  "coiffeur",
  "kapper",
  "friseur",
  "laundromat",
  "laverie",
  "wassalon",
  "hardware store",
  "bike shop",
  "car wash",
  "town hall",
  "mairie",
  "gemeentehuis",
  "police station",
];
const venue = new RegExp(`\\b(?:${venues.sort((a, b) => b.length - a.length).join("|")})\\b`, "u");
const proximity =
  /\b(?:near(?:by| .+)|close to|around .+|pres de|proche de|a proximite|in de buurt|dichtbij|nabij|in der nahe)\b/u;
const placeWords =
  /\b(?:address|adresse|adres|opening hours|openingsuren|openingstijden|horaires|offnungszeiten|directions to|itineraire|route naar|map of|where is)\b/u;
const commercial =
  /\b(?:api|app|download|review|reviews|recipe|meaning|definition|wiki|github|stock|logo|game|movie|film|book|song|lyrics|jobs|chart|charts)\b/u;
const technical =
  /\b(?:python|javascript|typescript|rust|java|programming|compiler|error|localhost|tcp|ip|socket|already in use|documentation|api|github|chart|charts)\b/u;
const street =
  /\b(?:street|road|avenue|lane|rue|boulevard|chaussee|place|strasse|platz|[\p{L}]*(?:straat|laan|steenweg|weg|plein))\b/u;

/** Precision over recall: a missed match costs a Maps click, a false one sends a query upstream. */
export function localIntent(query: string): boolean {
  const q = normalise(query);
  const count = q.split(" ").length;
  if (
    count < 2 ||
    count > 8 ||
    /[?]$/.test(q) ||
    /\bsite\s*:|["“”]|'[^']+'|https?:\/\/|www\.|\b[a-z0-9-]+\.[a-z]{2,}\b/u.test(q)
  )
    return false;
  const near = proximity.test(q);
  if (!near && technical.test(q)) return false;
  if (near || placeWords.test(q) || (/\b\d+[a-z]?\b/u.test(q) && street.test(q))) return true;
  const match = venue.exec(q);
  return !!match && !commercial.test(q) && q.replace(match[0], "").trim().length > 0;
}
