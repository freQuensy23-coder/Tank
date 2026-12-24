package feedparser

import "strings"

type wordSet map[string]bool

func words(list string) wordSet {
	set := wordSet{}
	for _, word := range strings.Fields(list) {
		set[word] = true
	}
	return set
}

var acceptableElements = words(`
a abbr acronym address area article aside audio b big blockquote br button canvas caption center cite
code col colgroup command datagrid datalist dd del details dfn dialog dir div dl dt em event-source
fieldset figcaption figure font footer form h1 h2 h3 h4 h5 h6 header hr i img input ins kbd keygen label
legend li m map menu meter multicol nav nextid noscript ol optgroup option output p pre progress q s
samp section select small sound source spacer span strike strong sub sup table tbody td textarea tfoot
th thead time tr tt u ul var video
`)

var acceptableAttributes = words(`
abbr accept accept-charset accesskey action align alt autocomplete autofocus axis background balance
bgcolor bgproperties border bordercolor bordercolordark bordercolorlight bottompadding cellpadding
cellspacing ch challenge char charoff charset checked choff cite class clear color cols colspan compact
contenteditable controls coords data datafld datapagesize datasrc datetime default delay dir disabled
draggable dynsrc enctype end face for form frame galleryimg gutter headers height hidden hidefocus high
href hreflang hspace icon id inputmode ismap keytype label lang leftspacing list longdesc loop loopcount
loopend loopstart low lowsrc max maxlength media method min multiple name nohref noshade nowrap open
optimum pattern ping point-size poster pqg preload prompt radiogroup readonly rel repeat-max repeat-min
replace required rev rightspacing rows rowspan rules scope selected shape size span src start step style
summary suppress tabindex target template title toppadding type unselectable urn usemap valign value
variable volume vrml vspace width wrap xml:lang
`)

var acceptableProperties = words(`
azimuth background-color border-bottom-color border-collapse border-color border-left-color
border-right-color border-top-color clear color cursor direction display elevation float font
font-family font-size font-style font-variant font-weight height letter-spacing line-height overflow
pause pause-after pause-before pitch pitch-range richness speak speak-header speak-numeral
speak-punctuation speech-rate stress text-align text-decoration text-indent unicode-bidi vertical-align
voice-family volume white-space width
`)

var acceptableKeywords = words(`
!important aqua auto black block blue bold both bottom brown center collapse dashed dotted fuchsia gray
green italic left lime maroon medium navy none normal nowrap olive pointer purple red right silver solid
teal top transparent underline white yellow
`)

var dangerousElements = words(`
applet script style
`)

var mathElements = words(`
annotation annotation-xml maction maligngroup malignmark math menclose merror mfenced mfrac mglyph mi
mlabeledtr mlongdiv mmultiscripts mn mo mover mpadded mphantom mprescripts mroot mrow ms mscarries
mscarry msgroup msline mspace msqrt msrow mstack mstyle msub msubsup msup mtable mtd mtext mtr munder
munderover none semantics
`)

var mathAttributes = words(`
accent accentunder actiontype align alignmentscope altimg altimg-height altimg-valign altimg-width
alttext bevelled charalign close columnalign columnlines columnspacing columnspan columnwidth crossout
decimalpoint denomalign depth dir display displaystyle edge encoding equalcolumns equalrows fence
fontstyle fontweight form frame framespacing groupalign height href id indentalign indentalignfirst
indentalignlast indentshift indentshiftfirst indentshiftlast indenttarget infixlinebreakstyle largeop
length linebreak linebreakmultchar linebreakstyle lineleading linethickness location longdivstyle lquote
lspace mathbackground mathcolor mathsize mathvariant maxsize minlabelspacing minsize movablelimits
notation numalign open other overflow position rowalign rowlines rowspacing rowspan rquote rspace
scriptlevel scriptminsize scriptsizemultiplier selection separator separators shift side src stackalign
stretchy subscriptshift superscriptshift symmetric voffset width xlink:href xlink:show xlink:type xmlns
xmlns:xlink
`)

var svgElements = words(`
a animate animateColor animateMotion animateTransform circle defs desc ellipse font-face font-face-name
font-face-src foreignObject g glyph hkern line linearGradient marker metadata missing-glyph mpath path
polygon polyline radialGradient rect set stop svg switch text title tspan use
`)

var svgAttributes = words(`
accent-height accumulate additive alphabetic arabic-form ascent attributeName attributeType baseProfile
bbox begin by calcMode cap-height class color color-rendering content cx cy d descent display dur dx dy
end fill fill-opacity fill-rule font-family font-size font-stretch font-style font-variant font-weight
from fx fy g1 g2 glyph-name gradientUnits hanging height horiz-adv-x horiz-origin-x id ideographic k
keyPoints keySplines keyTimes lang marker-end marker-mid marker-start markerHeight markerUnits
markerWidth mathematical max min name offset opacity orient origin overline-position overline-thickness
panose-1 path pathLength points preserveAspectRatio r refX refY repeatCount repeatDur requiredExtensions
requiredFeatures restart rotate rx ry slope stemh stemv stop-color stop-opacity strikethrough-position
strikethrough-thickness stroke stroke-dasharray stroke-dashoffset stroke-linecap stroke-linejoin
stroke-miterlimit stroke-opacity stroke-width systemLanguage target text-anchor to transform type u1 u2
underline-position underline-thickness unicode unicode-range units-per-em values version viewBox
visibility width widths x x-height x1 x2 xlink:actuate xlink:arcrole xlink:href xlink:role xlink:show
xlink:title xlink:type xml:base xml:lang xml:space xmlns xmlns:xlink y y1 y2 zoomAndPan
`)

var svgProperties = words(`
fill fill-opacity fill-rule stroke stroke-linecap stroke-linejoin stroke-opacity stroke-width
`)

var voidElements = words(`
area base basefont br col command embed frame hr img input isindex keygen link meta param source track
wbr
`)

var uriSchemes = words(`
aim callto cvs facetime feed file ftp git gopher gtalk h323 hdl http https imap irc irc6 ircs itms
magnet mailto mms msnim news nntp prospero rsync rtsp rtspu sftp shttp sip sips skype smb snews ssh svn
svn+ssh telnet wais ymsg
`)

var relativeURIs = words(`
a:href applet:codebase area:href audio:src blockquote:cite body:background del:cite form:action
frame:longdesc frame:src head:profile iframe:longdesc iframe:src img:longdesc img:src img:usemap
input:src input:usemap ins:cite link:href object:classid object:codebase object:data object:usemap
q:cite script:src source:src video:poster video:src
`)

var entityCodes = map[string]rune{
	"AElig":    198,
	"Aacute":   193,
	"Acirc":    194,
	"Agrave":   192,
	"Alpha":    913,
	"Aring":    197,
	"Atilde":   195,
	"Auml":     196,
	"Beta":     914,
	"Ccedil":   199,
	"Chi":      935,
	"Dagger":   8225,
	"Delta":    916,
	"ETH":      208,
	"Eacute":   201,
	"Ecirc":    202,
	"Egrave":   200,
	"Epsilon":  917,
	"Eta":      919,
	"Euml":     203,
	"Gamma":    915,
	"Iacute":   205,
	"Icirc":    206,
	"Igrave":   204,
	"Iota":     921,
	"Iuml":     207,
	"Kappa":    922,
	"Lambda":   923,
	"Mu":       924,
	"Ntilde":   209,
	"Nu":       925,
	"OElig":    338,
	"Oacute":   211,
	"Ocirc":    212,
	"Ograve":   210,
	"Omega":    937,
	"Omicron":  927,
	"Oslash":   216,
	"Otilde":   213,
	"Ouml":     214,
	"Phi":      934,
	"Pi":       928,
	"Prime":    8243,
	"Psi":      936,
	"Rho":      929,
	"Scaron":   352,
	"Sigma":    931,
	"THORN":    222,
	"Tau":      932,
	"Theta":    920,
	"Uacute":   218,
	"Ucirc":    219,
	"Ugrave":   217,
	"Upsilon":  933,
	"Uuml":     220,
	"Xi":       926,
	"Yacute":   221,
	"Yuml":     376,
	"Zeta":     918,
	"aacute":   225,
	"acirc":    226,
	"acute":    180,
	"aelig":    230,
	"agrave":   224,
	"alefsym":  8501,
	"alpha":    945,
	"amp":      38,
	"and":      8743,
	"ang":      8736,
	"aring":    229,
	"asymp":    8776,
	"atilde":   227,
	"auml":     228,
	"bdquo":    8222,
	"beta":     946,
	"brvbar":   166,
	"bull":     8226,
	"cap":      8745,
	"ccedil":   231,
	"cedil":    184,
	"cent":     162,
	"chi":      967,
	"circ":     710,
	"clubs":    9827,
	"cong":     8773,
	"copy":     169,
	"crarr":    8629,
	"cup":      8746,
	"curren":   164,
	"dArr":     8659,
	"dagger":   8224,
	"darr":     8595,
	"deg":      176,
	"delta":    948,
	"diams":    9830,
	"divide":   247,
	"eacute":   233,
	"ecirc":    234,
	"egrave":   232,
	"empty":    8709,
	"emsp":     8195,
	"ensp":     8194,
	"epsilon":  949,
	"equiv":    8801,
	"eta":      951,
	"eth":      240,
	"euml":     235,
	"euro":     8364,
	"exist":    8707,
	"fnof":     402,
	"forall":   8704,
	"frac12":   189,
	"frac14":   188,
	"frac34":   190,
	"frasl":    8260,
	"gamma":    947,
	"ge":       8805,
	"gt":       62,
	"hArr":     8660,
	"harr":     8596,
	"hearts":   9829,
	"hellip":   8230,
	"iacute":   237,
	"icirc":    238,
	"iexcl":    161,
	"igrave":   236,
	"image":    8465,
	"infin":    8734,
	"int":      8747,
	"iota":     953,
	"iquest":   191,
	"isin":     8712,
	"iuml":     239,
	"kappa":    954,
	"lArr":     8656,
	"lambda":   955,
	"lang":     9001,
	"laquo":    171,
	"larr":     8592,
	"lceil":    8968,
	"ldquo":    8220,
	"le":       8804,
	"lfloor":   8970,
	"lowast":   8727,
	"loz":      9674,
	"lrm":      8206,
	"lsaquo":   8249,
	"lsquo":    8216,
	"lt":       60,
	"macr":     175,
	"mdash":    8212,
	"micro":    181,
	"middot":   183,
	"minus":    8722,
	"mu":       956,
	"nabla":    8711,
	"nbsp":     160,
	"ndash":    8211,
	"ne":       8800,
	"ni":       8715,
	"not":      172,
	"notin":    8713,
	"nsub":     8836,
	"ntilde":   241,
	"nu":       957,
	"oacute":   243,
	"ocirc":    244,
	"oelig":    339,
	"ograve":   242,
	"oline":    8254,
	"omega":    969,
	"omicron":  959,
	"oplus":    8853,
	"or":       8744,
	"ordf":     170,
	"ordm":     186,
	"oslash":   248,
	"otilde":   245,
	"otimes":   8855,
	"ouml":     246,
	"para":     182,
	"part":     8706,
	"permil":   8240,
	"perp":     8869,
	"phi":      966,
	"pi":       960,
	"piv":      982,
	"plusmn":   177,
	"pound":    163,
	"prime":    8242,
	"prod":     8719,
	"prop":     8733,
	"psi":      968,
	"quot":     34,
	"rArr":     8658,
	"radic":    8730,
	"rang":     9002,
	"raquo":    187,
	"rarr":     8594,
	"rceil":    8969,
	"rdquo":    8221,
	"real":     8476,
	"reg":      174,
	"rfloor":   8971,
	"rho":      961,
	"rlm":      8207,
	"rsaquo":   8250,
	"rsquo":    8217,
	"sbquo":    8218,
	"scaron":   353,
	"sdot":     8901,
	"sect":     167,
	"shy":      173,
	"sigma":    963,
	"sigmaf":   962,
	"sim":      8764,
	"spades":   9824,
	"sub":      8834,
	"sube":     8838,
	"sum":      8721,
	"sup":      8835,
	"sup1":     185,
	"sup2":     178,
	"sup3":     179,
	"supe":     8839,
	"szlig":    223,
	"tau":      964,
	"there4":   8756,
	"theta":    952,
	"thetasym": 977,
	"thinsp":   8201,
	"thorn":    254,
	"tilde":    732,
	"times":    215,
	"trade":    8482,
	"uArr":     8657,
	"uacute":   250,
	"uarr":     8593,
	"ucirc":    251,
	"ugrave":   249,
	"uml":      168,
	"upsih":    978,
	"upsilon":  965,
	"uuml":     252,
	"weierp":   8472,
	"xi":       958,
	"yacute":   253,
	"yen":      165,
	"yuml":     255,
	"zeta":     950,
	"zwj":      8205,
	"zwnj":     8204,
}

var windowsRunes = map[rune]rune{
	128: 0x20ac,
	130: 0x201a,
	131: 0x192,
	132: 0x201e,
	133: 0x2026,
	134: 0x2020,
	135: 0x2021,
	136: 0x2c6,
	137: 0x2030,
	138: 0x160,
	139: 0x2039,
	140: 0x152,
	142: 0x17d,
	145: 0x2018,
	146: 0x2019,
	147: 0x201c,
	148: 0x201d,
	149: 0x2022,
	150: 0x2013,
	151: 0x2014,
	152: 0x2dc,
	153: 0x2122,
	154: 0x161,
	155: 0x203a,
	156: 0x153,
	158: 0x17e,
	159: 0x178,
}

var knownNamespaces = map[string]string{
	"":                                                               "",
	"http://backend.userland.com/rss":                                "",
	"http://blogs.law.harvard.edu/tech/rss":                          "",
	"http://purl.org/rss/1.0/":                                       "",
	"http://my.netscape.com/rdf/simple/0.9/":                         "",
	"http://example.com/newformat#":                                  "",
	"http://example.com/necho":                                       "",
	"http://purl.org/echo/":                                          "",
	"uri/of/echo/namespace#":                                         "",
	"http://purl.org/pie/":                                           "",
	"http://purl.org/atom/ns#":                                       "",
	"http://www.w3.org/2005/atom":                                    "",
	"http://purl.org/rss/1.0/modules/rss091#":                        "",
	"http://webns.net/mvcb/":                                         "admin",
	"http://purl.org/rss/1.0/modules/aggregation/":                   "ag",
	"http://purl.org/rss/1.0/modules/annotate/":                      "annotate",
	"http://media.tangent.org/rss/1.0/":                              "audio",
	"http://backend.userland.com/blogchannelmodule":                  "blogChannel",
	"http://creativecommons.org/ns#license":                          "cc",
	"http://web.resource.org/cc/":                                    "cc",
	"http://cyber.law.harvard.edu/rss/creativecommonsrssmodule.html": "creativeCommons",
	"http://backend.userland.com/creativecommonsrssmodule":           "creativeCommons",
	"http://purl.org/rss/1.0/modules/company":                        "co",
	"http://purl.org/rss/1.0/modules/content/":                       "content",
	"http://my.theinfo.org/changed/1.0/rss/":                         "cp",
	"http://purl.org/dc/elements/1.1/":                               "dc",
	"http://purl.org/dc/terms/":                                      "dcterms",
	"http://purl.org/rss/1.0/modules/email/":                         "email",
	"http://purl.org/rss/1.0/modules/event/":                         "ev",
	"http://rssnamespace.org/feedburner/ext/1.0":                     "feedburner",
	"http://freshmeat.net/rss/fm/":                                   "fm",
	"http://xmlns.com/foaf/0.1/":                                     "foaf",
	"http://www.w3.org/2003/01/geo/wgs84_pos#":                       "geo",
	"http://www.georss.org/georss":                                   "georss",
	"http://www.opengis.net/gml":                                     "gml",
	"http://postneo.com/icbm/":                                       "icbm",
	"http://purl.org/rss/1.0/modules/image/":                         "image",
	"http://www.itunes.com/dtds/podcast-1.0.dtd":                     "itunes",
	"http://example.com/dtds/podcast-1.0.dtd":                        "itunes",
	"http://purl.org/rss/1.0/modules/link/":                          "l",
	"http://search.yahoo.com/mrss":                                   "media",
	"http://search.yahoo.com/mrss/":                                  "media",
	"http://madskills.com/public/xml/rss/module/pingback/":           "pingback",
	"http://prismstandard.org/namespaces/1.2/basic/":                 "prism",
	"http://www.w3.org/1999/02/22-rdf-syntax-ns#":                    "rdf",
	"http://www.w3.org/2000/01/rdf-schema#":                          "rdfs",
	"http://purl.org/rss/1.0/modules/reference/":                     "ref",
	"http://purl.org/rss/1.0/modules/richequiv/":                     "reqv",
	"http://purl.org/rss/1.0/modules/search/":                        "search",
	"http://purl.org/rss/1.0/modules/slash/":                         "slash",
	"http://schemas.xmlsoap.org/soap/envelope/":                      "soap",
	"http://purl.org/rss/1.0/modules/servicestatus/":                 "ss",
	"http://hacks.benhammersley.com/rss/streaming/":                  "str",
	"http://purl.org/rss/1.0/modules/subscription/":                  "sub",
	"http://purl.org/rss/1.0/modules/syndication/":                   "sy",
	"http://schemas.pocketsoap.com/rss/mydescmodule/":                "szf",
	"http://purl.org/rss/1.0/modules/taxonomy/":                      "taxo",
	"http://purl.org/rss/1.0/modules/threading/":                     "thr",
	"http://purl.org/rss/1.0/modules/textinput/":                     "ti",
	"http://madskills.com/public/xml/rss/module/trackback/":          "trackback",
	"http://wellformedweb.org/commentapi/":                           "wfw",
	"http://purl.org/rss/1.0/modules/wiki/":                          "wiki",
	"http://www.w3.org/1999/xhtml":                                   "xhtml",
	"http://www.w3.org/1999/xlink":                                   "xlink",
	"http://www.w3.org/xml/1998/namespace":                           "xml",
	"http://podlove.org/simple-chapters":                             "psc",
}
